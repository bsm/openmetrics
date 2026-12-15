package openmetrics

import (
	"errors"
	"math"
	"strconv"
	"sync"
	"time"
)

// HistogramFamily is a metric family of Histograms.
type HistogramFamily interface {
	MetricFamily

	// With returns a Histogram for the given label values.
	With(labelValues ...string) Histogram
}

// ----------------------------------------------------------------------------

// HistogramOptions configure Histogram instances.
type HistogramOptions struct {
	CreatedAt time.Time    // defaults to time.Now()
	OnError   ErrorHandler // defaults to WarnOnError
}

// Histogram is a Metric.
type Histogram interface {
	Metric

	// Observe adds an observation. Attempts to pass negative, NaN or infinity
	// values will result in an error.
	Observe(float64)

	// ObserveExemplar adds an observation using an exemplar. Attempts to pass
	// negative, NaN or infinity values will result in an error. Invalid exemplars
	// will be silently discarded.
	ObserveExemplar(*Exemplar)

	// Reset resets the histogram to its original state.
	Reset(HistogramOptions)

	// Created returns the created time.
	Created() time.Time
	// Sum returns the sum of all observations.
	Sum() float64
	// Count returns the total number of observations.
	Count() int64
	// NumBuckets returns the number of threshold buckets.
	NumBuckets() int
	// Exemplar returns the exemplar at bucket index. It is shared: do not
	// modify it.
	Exemplar(bucket int) *Exemplar
}

type histogram struct {
	errorReporter
	sum     float64
	count   int64
	created time.Time

	bounds  []float64
	buckets []histogramBucket

	mu sync.RWMutex
}

type histogramBucket struct {
	count    int64
	exemplar *Exemplar
	label    Label
}

func (b *histogramBucket) Reset() {
	b.count = 0
	b.exemplar = nil
}

// NewHistogram inits a new histogram. The bucket boundaries for that are
// described by the bounds. Each boundary defines the upper threshold bound of a
// bucket.
//
// When len(bounds) is 0 the histogram will be created with a single bucket with
// an +Inf threshold.
func NewHistogram(bounds []float64, opts HistogramOptions) (Histogram, error) {
	if err := histogramValidateBounds(bounds); err != nil {
		return nil, err
	}

	// trim bounds
	if n := len(bounds); n != 0 && math.IsInf(bounds[n-1], 1) {
		bounds = bounds[:n-1]
	}

	// create buckets
	buckets := make([]histogramBucket, len(bounds)+1)
	for i, b := range bounds {
		buckets[i].label = Label{Name: "le", Value: strconv.FormatFloat(b, 'g', -1, 64)}
	}
	buckets[len(bounds)].label = Label{Name: "le", Value: "+Inf"}

	m := &histogram{
		bounds:  bounds,
		buckets: buckets,
	}
	m.Reset(opts)
	return m, nil
}

func (m *histogram) AppendPoints(dst []MetricPoint, _ *Desc) ([]MetricPoint, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	for _, b := range m.buckets {
		dst = append(dst, MetricPoint{
			Suffix:   SuffixBucket,
			Value:    float64(b.count),
			Label:    b.label,
			Exemplar: b.exemplar,
		})
	}

	return append(dst,
		MetricPoint{Suffix: SuffixCount, Value: float64(m.count)},
		MetricPoint{Suffix: SuffixSum, Value: m.sum},
		MetricPoint{Suffix: SuffixCreated, Value: asEpoch(m.created)},
	), nil
}

func (m *histogram) Observe(val float64) {
	if err := checkValue(val, errHistogramValNegative, errHistogramValNaN, errHistogramValInf); err != nil {
		m.handleError(err)
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.sum += val
	m.count++

	m.incrementBuckets(val)
}

func (m *histogram) ObserveExemplar(ex *Exemplar) {
	if err := checkValue(ex.Value, errHistogramValNegative, errHistogramValNaN, errHistogramValInf); err != nil {
		m.handleError(err)
		return
	}

	if err := ex.Validate(); err != nil {
		m.handleError(err)
		m.Observe(ex.Value)
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.sum += ex.Value
	m.count++

	bk := m.incrementBuckets(ex.Value)
	bk.exemplar = ex.clone()
}

func (m *histogram) Reset(opts HistogramOptions) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.sum = 0
	m.count = 0
	m.created = opts.CreatedAt
	m.setErrorHandler(opts.OnError)
	for i := range m.buckets {
		m.buckets[i].Reset()
	}

	if m.created.IsZero() {
		m.created = time.Now()
	}
}

func (m *histogram) Created() time.Time {
	m.mu.RLock()
	v := m.created
	m.mu.RUnlock()
	return v
}

func (m *histogram) Sum() float64 {
	m.mu.RLock()
	v := m.sum
	m.mu.RUnlock()
	return v
}

func (m *histogram) Count() int64 {
	m.mu.RLock()
	v := m.count
	m.mu.RUnlock()
	return v
}

func (m *histogram) NumBuckets() int {
	return len(m.buckets)
}

func (m *histogram) Exemplar(n int) *Exemplar {
	if n < 0 || n >= len(m.buckets) {
		return nil
	}

	m.mu.RLock()
	v := m.buckets[n].exemplar
	m.mu.RUnlock()
	return v
}

// incrementBuckets increments affected buckets and returns one specific to given val.
func (m *histogram) incrementBuckets(val float64) ( /* matching bucket */ bk *histogramBucket) {
	// increment +Inf bucket
	bk = &m.buckets[len(m.bounds)]
	bk.count++

	// increment matching buckets (in descending order)
	for i := len(m.bounds) - 1; i >= 0 && val <= m.bounds[i]; i-- {
		bk = &m.buckets[i]
		bk.count++
	}

	return bk
}

type nullHistogram struct{}

func (nullHistogram) AppendPoints(dst []MetricPoint, _ *Desc) ([]MetricPoint, error) { return dst, nil }

func (nullHistogram) Observe(_ float64)           {}
func (nullHistogram) ObserveExemplar(_ *Exemplar) {}
func (nullHistogram) Reset(_ HistogramOptions)    {}
func (nullHistogram) Created() time.Time          { return time.Time{} }
func (nullHistogram) Sum() float64                { return 0.0 }
func (nullHistogram) Count() int64                { return 0 }
func (nullHistogram) NumBuckets() int             { return 1 }
func (nullHistogram) Exemplar(_ int) *Exemplar    { return nil }

var (
	errHistogramBoundsNaN    = errors.New("histogram bounds must not contain NaN")
	errHistogramBoundsNonAsc = errors.New("histogram bounds must be in strictly ascending order")

	errHistogramValNegative = errors.New("histograms cannot accept negative values")
	errHistogramValNaN      = errors.New("histograms cannot accept NaN values")
	errHistogramValInf      = errors.New("histograms cannot accept infinity values")
)

func histogramValidateBounds(bounds []float64) error {
	for i, b := range bounds {
		if math.IsNaN(b) {
			return errHistogramBoundsNaN
		}

		if i != 0 && b <= bounds[i-1] {
			return errHistogramBoundsNonAsc
		}
	}
	return nil
}
