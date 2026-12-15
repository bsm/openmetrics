package openmetrics

import (
	"slices"
	"sync"
	"sync/atomic"
)

// ContentType is the official content type of an openmetrics document.
const ContentType = "application/openmetrics-text; version=1.0.0; charset=utf-8"

// MetricPoint is a point in a Metric.
type MetricPoint struct {
	Suffix   MetricSuffix
	Value    float64
	Label    Label
	Exemplar *Exemplar
}

// MetricType defines the type of a Metric.
type MetricType uint8

func (t MetricType) String() string {
	switch t {
	case GaugeType:
		return "gauge"
	case CounterType:
		return "counter"
	case StateSetType:
		return "stateset"
	case InfoType:
		return "info"
	case HistogramType:
		return "histogram"
	case _GaugeHistogramType:
		return "gaugehistogram"
	case SummaryType:
		return "summary"
	default:
		return "unknown"
	}
}

const (
	// UnknownType must use unknown MetricPoint values.
	UnknownType MetricType = iota
	// GaugeType must use gauge MetricPoint values.
	GaugeType
	// Counter must use counter MetricPoint values.
	CounterType
	// StateSetType set must use stateset MetricPoint values.
	StateSetType
	// InfoType must use info MetricPoint values.
	InfoType
	// HistogramType must use histogram MetricPoint values.
	HistogramType
	// GaugeHistogramType must use gaugehistogram value MetricPoint values.
	_GaugeHistogramType
	// Summary quantiles must use summary value MetricPoint values.
	SummaryType
)

// MetricSuffix defines the metric suffix value.
type MetricSuffix uint8

// String returns the suffix.
func (m MetricSuffix) String() string {
	switch m {
	case SuffixTotal:
		return "_total"
	case SuffixCreated:
		return "_created"
	case SuffixCount:
		return "_count"
	case SuffixSum:
		return "_sum"
	case SuffixBucket:
		return "_bucket"
	case _SuffixGCount:
		return "_gcount"
	case _SuffixGSum:
		return "_gsum"
	case SuffixInfo:
		return "_info"
	default:
		return ""
	}
}

// MetricSuffix enum.
const (
	SuffixEmpty   MetricSuffix = iota // gauge, stateset, unknown, summary
	SuffixTotal                       // counter
	SuffixCreated                     // counter, histogram, summary
	SuffixCount                       // histogram, summary
	SuffixSum                         // histogram, summary
	SuffixBucket                      // histogram, gaugehistogram
	_SuffixGCount                     // gaugehistogram
	_SuffixGSum                       // gaugehistogram
	SuffixInfo                        // info
	suffixTerminator
)

// A Metric collects metric data.
type Metric interface {
	AppendPoints([]MetricPoint, *Desc) ([]MetricPoint, error)
}

// ----------------------------------------------------------------------------

// A MetricFamily wraps a family of Metrics, where every Metric
// MUST have a unique LabelSet.
type MetricFamily interface {
	// ID returns the numeric metric family ID.
	ID() uint64
	// Desc exposed the metric family description.
	Desc() *Desc
	// Type returns the metric type.
	Type() MetricType
	// NumMetrics returns the number of metrics in the family.
	NumMetrics() int
}

// family implements the typed *Family interfaces, e.g. family[Counter] is a
// CounterFamily. null is returned (after reporting the error) when With
// fails.
type family[M Metric] struct {
	metricFamily
	null M
}

func (f *family[M]) With(labelValues ...string) M {
	met, err := f.with(labelValues...)
	if err != nil {
		f.onError(err)
		return f.null
	}
	return met.(M)
}

type metricWithLabels struct {
	met Metric
	lvs []string // padded to len(desc.Labels)
}

// sameLabels reports whether m has the given label values; missing values
// count as empty, as in calculateLabelID.
func (m *metricWithLabels) sameLabels(lvs []string) bool {
	if len(lvs) > len(m.lvs) {
		return false
	}
	for i, v := range m.lvs {
		if i < len(lvs) && lvs[i] != v || i >= len(lvs) && v != "" {
			return false
		}
	}
	return true
}

type metricFamily struct {
	desc    Desc
	id      uint64 // desc.calcID(), computed once
	mt      MetricType
	factory func() (Metric, error)
	onError ErrorHandler

	// metrics maps a label hash to the metrics with that hash. With reads it
	// without a lock (sync.Map loads take ~1ns, an RLock ~75ns when many
	// goroutines use it). Values are []*metricWithLabels, usually of length 1
	// (more only on a hash collision); they are never changed, only replaced.
	metrics sync.Map
	num     atomic.Int64
	mu      sync.Mutex // serialises inserts
}

func (f *metricFamily) ID() uint64       { return f.id }
func (f *metricFamily) Desc() *Desc      { return &f.desc }
func (f *metricFamily) Type() MetricType { return f.mt }
func (f *metricFamily) NumMetrics() int  { return int(f.num.Load()) }

func (f *metricFamily) with(lvs ...string) (Metric, error) {
	labelID := calculateLabelID(len(f.desc.Labels), lvs)
	if met := f.lookup(labelID, lvs); met != nil {
		return met, nil
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if met := f.lookup(labelID, lvs); met != nil {
		return met, nil
	}

	if err := f.desc.validateLabelValues(lvs); err != nil {
		return nil, err
	}

	met, err := f.factory()
	if err != nil {
		return nil, err
	}

	var same []*metricWithLabels
	if v, ok := f.metrics.Load(labelID); ok {
		same = v.([]*metricWithLabels)
	}
	// Clip, so append copies: readers may hold the old slice.
	same = append(slices.Clip(same), &metricWithLabels{met: met, lvs: f.desc.copyLabelValues(lvs)})
	f.metrics.Store(labelID, same)
	f.num.Add(1)
	return met, nil
}

func (f *metricFamily) lookup(labelID uint64, lvs []string) Metric {
	v, ok := f.metrics.Load(labelID)
	if !ok {
		return nil
	}
	for _, m := range v.([]*metricWithLabels) {
		if m.sameLabels(lvs) {
			return m.met
		}
	}
	return nil
}

func (f *metricFamily) snapshot(s *snapshot) error {
	s.Reset(f.desc, f.mt)

	if !s.sorted {
		f.metrics.Range(s.appendFn)
		return s.err
	}

	f.metrics.Range(s.collectIDFn)
	slices.Sort(s.ids)
	for _, id := range s.ids {
		if v, ok := f.metrics.Load(id); ok {
			s.appendFn(id, v)
		}
	}
	return s.err
}
