package openmetrics

import (
	"fmt"
	"io"
	"slices"
	"sync"
	"time"
)

// ErrAlreadyRegistered is returned when a metric is already registered.
// Existing is the registered family, for example a CounterFamily, so callers
// can reuse it: errors.AsType[ErrAlreadyRegistered](err), then
// e.Existing.(CounterFamily).
type ErrAlreadyRegistered struct {
	Existing MetricFamily
}

func (e ErrAlreadyRegistered) Error() string {
	return fmt.Sprintf("metric %q is already registered", e.Existing.Desc().FullName())
}

var defaultRegistry = NewRegistry()

// A Registry registers metric families and periodically collects their states.
type Registry struct {
	// Custom error handler, defaults to WarnOnError. Set it before registering
	// metrics: each family and metric keeps the handler it was created with.
	OnError ErrorHandler

	now     func() time.Time
	sorted  bool      // see NewConsistentRegistry
	scrapes sync.Pool // *scrape, so concurrent WriteTo calls do not wait for each other

	mu   sync.Mutex // guards fams and byID; never held while writing
	fams []*metricFamily
	byID map[uint64]MetricFamily
}

// scrape holds the buffers of one WriteTo call.
type scrape struct {
	snap  snapshot
	bw    bufferedWriter
	count countingWriter
}

// DefaultRegistry returns the default registry instance.
func DefaultRegistry() *Registry {
	return defaultRegistry
}

// NewRegistry returns a new registry instance.
func NewRegistry() *Registry {
	return &Registry{
		now: time.Now,
	}
}

// NewConsistentRegistry created a new registry instance that uses a custom time
// function and produces consistent outputs. This is useful for tests.
func NewConsistentRegistry(now func() time.Time) *Registry {
	reg := NewRegistry()
	reg.now = now
	reg.sorted = true
	return reg
}

// AddCounter registers a counter.
func (r *Registry) AddCounter(desc Desc) (CounterFamily, error) {
	fam, err := addFamily(r, desc, CounterType, Counter(nullCounter{}), func() (Metric, error) {
		return NewCounter(CounterOptions{CreatedAt: r.now(), OnError: r.onError()}), nil
	})
	if err != nil {
		return nil, err
	}
	return fam, nil
}

// Counter registers a counter. It panics on errors.
func (r *Registry) Counter(desc Desc) CounterFamily {
	return must(r.AddCounter(desc))
}

// AddGauge registers a gauge.
func (r *Registry) AddGauge(desc Desc) (GaugeFamily, error) {
	return r.addGauge(desc, GaugeType)
}

// Gauge registers a gauge. It panics on errors.
func (r *Registry) Gauge(desc Desc) GaugeFamily {
	return must(r.AddGauge(desc))
}

// AddHistogram registers a histogram.
//
// The bucket boundaries for that are described
// by the bounds. Each boundary defines the upper threshold bound of a bucket.
//
// When len(bounds) is 0 the histogram will be created with a single bucket with
// an +Inf threshold.
func (r *Registry) AddHistogram(desc Desc, bounds []float64) (HistogramFamily, error) {
	// instant sanity check
	if err := histogramValidateBounds(bounds); err != nil {
		return nil, err
	}

	bounds = slices.Clone(bounds) // the caller may change theirs later
	fam, err := addFamily(r, desc, HistogramType, Histogram(nullHistogram{}), func() (Metric, error) {
		return NewHistogram(bounds, HistogramOptions{CreatedAt: r.now(), OnError: r.onError()})
	})
	if err != nil {
		return nil, err
	}
	return fam, nil
}

// Histogram registers a histogram. It panics on errors. See AddHistogram.
func (r *Registry) Histogram(desc Desc, bounds []float64) HistogramFamily {
	return must(r.AddHistogram(desc, bounds))
}

// AddInfo registers an info.
func (r *Registry) AddInfo(desc Desc) (InfoFamily, error) {
	fam, err := addFamily(r, desc, InfoType, Info(nullInfo{}), func() (Metric, error) {
		return NewInfo(InfoOptions{}), nil
	})
	if err != nil {
		return nil, err
	}
	return fam, nil
}

// Info registers an info. It panics on errors.
func (r *Registry) Info(desc Desc) InfoFamily {
	return must(r.AddInfo(desc))
}

// AddStateSet registers a state set.
func (r *Registry) AddStateSet(desc Desc, names []string) (StateSetFamily, error) {
	names = slices.Clone(names) // the caller may change theirs later
	fam, err := addFamily(r, desc, StateSetType, StateSet(nullStateSet{}), func() (Metric, error) {
		return NewStateSet(names, StateSetOptions{OnError: r.onError()}), nil
	})
	if err != nil {
		return nil, err
	}
	return fam, nil
}

// StateSet registers a state set. It panics on errors.
func (r *Registry) StateSet(desc Desc, names []string) StateSetFamily {
	return must(r.AddStateSet(desc, names))
}

// AddSummary registers a summary.
func (r *Registry) AddSummary(desc Desc) (SummaryFamily, error) {
	fam, err := addFamily(r, desc, SummaryType, Summary(nullSummary{}), func() (Metric, error) {
		return NewSummary(SummaryOptions{CreatedAt: r.now(), OnError: r.onError()})
	})
	if err != nil {
		return nil, err
	}
	return fam, nil
}

// Summary registers a summary. It panics on errors.
func (r *Registry) Summary(desc Desc) SummaryFamily {
	return must(r.AddSummary(desc))
}

// AddGaugeFunc registers a family of gauges whose values are read from
// functions on every scrape. See FuncFamily.
func (r *Registry) AddGaugeFunc(desc Desc) (FuncFamily, error) {
	return r.addFunc(desc, GaugeType, false)
}

// GaugeFunc registers a family of function gauges. It panics on errors.
func (r *Registry) GaugeFunc(desc Desc) FuncFamily {
	return must(r.AddGaugeFunc(desc))
}

// AddCounterFunc registers a family of counters whose totals are read from
// functions on every scrape. See FuncFamily. The functions must return
// totals that never go down. Counters read this way have no _created sample.
func (r *Registry) AddCounterFunc(desc Desc) (FuncFamily, error) {
	return r.addFunc(desc, CounterType, true)
}

// CounterFunc registers a family of function counters. It panics on errors.
func (r *Registry) CounterFunc(desc Desc) FuncFamily {
	return must(r.AddCounterFunc(desc))
}

// AddUnknown registers an unknown.
func (r *Registry) AddUnknown(desc Desc) (GaugeFamily, error) {
	return r.addGauge(desc, UnknownType)
}

// Unknown registers an unknown. It panics on errors.
func (r *Registry) Unknown(desc Desc) GaugeFamily {
	return must(r.AddUnknown(desc))
}

// WriteTo implements io.WriterTo interface.
func (r *Registry) WriteTo(w io.Writer) (int64, error) {
	// fams is only appended to, so this copy stays valid without the lock.
	r.mu.Lock()
	fams := r.fams
	r.mu.Unlock()

	sc, _ := r.scrapes.Get().(*scrape)
	if sc == nil {
		sc = new(scrape)
	}
	defer func() {
		sc.bw.Reset(nil) // do not keep w alive in the pool
		sc.count = countingWriter{}
		r.scrapes.Put(sc)
	}()

	sc.snap.sorted = r.sorted
	sc.count = countingWriter{w: w}
	sc.bw.Reset(&sc.count)

	for _, fam := range fams {
		if err := fam.snapshot(&sc.snap); err != nil {
			return sc.count.n, err
		}
		sc.snap.writeTo(&sc.bw)
	}
	_, _ = sc.bw.WriteString("# EOF\n")

	err := sc.bw.Flush()
	return sc.count.n, err
}

func (r *Registry) addGauge(desc Desc, mt MetricType) (GaugeFamily, error) {
	fam, err := addFamily(r, desc, mt, Gauge(nullGauge{}), func() (Metric, error) {
		return NewGauge(GaugeOptions{}), nil
	})
	if err != nil {
		return nil, err
	}
	return fam, nil
}

func (r *Registry) addFunc(desc Desc, mt MetricType, counter bool) (FuncFamily, error) {
	suffix := SuffixEmpty
	if counter {
		suffix = SuffixTotal
	}

	fam := new(funcFamily)
	if err := r.register(fam, &fam.metricFamily, desc, mt, func() (Metric, error) {
		return &funcMetric{suffix: suffix, counter: counter, onError: r.onError()}, nil
	}); err != nil {
		return nil, err
	}
	return fam, nil
}

// addFamily validates desc and registers a new family. The Add* methods check
// the error themselves, so they return a nil interface and not a nil pointer.
func addFamily[M Metric](r *Registry, desc Desc, mt MetricType, null M, factory func() (Metric, error)) (*family[M], error) {
	fam := &family[M]{null: null}
	if err := r.register(fam, &fam.metricFamily, desc, mt, factory); err != nil {
		return nil, err
	}
	return fam, nil
}

// register validates desc, fills base (the metricFamily inside fam) and adds
// fam to the registry.
func (r *Registry) register(fam MetricFamily, base *metricFamily, desc Desc, mt MetricType, factory func() (Metric, error)) error {
	if err := desc.Validate(); err != nil {
		return err
	}

	base.desc = desc
	base.id = desc.calcID()
	base.mt = mt
	base.factory = factory
	base.onError = r.onError()

	r.mu.Lock()
	defer r.mu.Unlock()

	if existing, ok := r.byID[base.id]; ok {
		return ErrAlreadyRegistered{Existing: existing}
	}
	if r.byID == nil {
		r.byID = make(map[uint64]MetricFamily)
	}
	r.byID[base.id] = fam
	r.fams = append(r.fams, base)
	return nil
}

func (r *Registry) onError() ErrorHandler {
	if r.OnError != nil {
		return r.OnError
	}
	return WarnOnError
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}
