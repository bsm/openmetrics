package openmetrics

import "sync/atomic"

// FuncFamily is a family of metrics whose values are read from functions on
// every scrape. Use it for values that already exist elsewhere, such as
// sql.DB.Stats or a queue length, instead of copying them into a Gauge or
// Counter on a timer.
type FuncFamily interface {
	MetricFamily

	// Set sets the function that returns the value for the given label values,
	// replacing an earlier one; nil removes it. fn is called from
	// Registry.WriteTo, so it must be quick and safe for concurrent use.
	Set(fn func() float64, labelValues ...string)
}

type funcFamily struct {
	metricFamily
}

func (f *funcFamily) Set(fn func() float64, labelValues ...string) {
	met, err := f.with(labelValues...)
	if err != nil {
		f.onError(err)
		return
	}

	m := met.(*funcMetric)
	if fn == nil {
		m.fn.Store(nil)
		return
	}
	m.fn.Store(&fn)
}

// funcMetric is a gauge or counter (see fam.mt) that reads its value from fn.
type funcMetric struct {
	fn  atomic.Pointer[func() float64]
	fam *metricFamily
}

func (m *funcMetric) AppendPoints(dst []MetricPoint, _ *Desc) ([]MetricPoint, error) {
	fn := m.fn.Load()
	if fn == nil {
		return dst, nil
	}

	val := (*fn)()
	if m.fam.mt != CounterType {
		return append(dst, MetricPoint{Value: val}), nil
	}

	// Skip a bad counter value, but do not fail the whole scrape.
	if err := checkValue(val, errCounterNegative, errCounterNaN, errCounterInf); err != nil {
		m.fam.onError(err)
		return dst, nil
	}
	return append(dst, MetricPoint{Suffix: SuffixTotal, Value: val}), nil
}
