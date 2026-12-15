package openmetrics

import (
	"math"
	"sync/atomic"
)

// GaugeFamily is a metric family of Gauges.
type GaugeFamily interface {
	MetricFamily

	// With returns a Gauge for the given label values.
	With(labelValues ...string) Gauge
}

// ----------------------------------------------------------------------------

const float64BitsNaN = 0x7FF9000000000001

// GaugeOptions configure Gauge instances.
type GaugeOptions struct{}

// Gauge is a Metric.
type Gauge interface {
	Metric

	// Set sets the value.
	Set(val float64)
	// Add increments the value.
	Add(val float64)
	// Value returns the current value.
	Value() float64
	// Reset resets the gauge to its original state.
	Reset(GaugeOptions)
}

// gauge holds the float64 bits of its value. float64BitsNaN marks a gauge
// that was never set: it is left out of the output.
type gauge struct{ bits atomic.Uint64 }

// NewGauge inits a new Gauge.
func NewGauge(_ GaugeOptions) Gauge {
	m := new(gauge)
	m.bits.Store(float64BitsNaN)
	return m
}

func (m *gauge) AppendPoints(dst []MetricPoint, _ *Desc) ([]MetricPoint, error) {
	bits := m.bits.Load()
	if bits == float64BitsNaN {
		return dst, nil
	}
	return append(dst, MetricPoint{Value: math.Float64frombits(bits)}), nil
}

func (m *gauge) Set(val float64) {
	m.bits.Store(math.Float64bits(val))
}

func (m *gauge) Add(val float64) {
	for {
		cur := m.bits.Load()
		sum := math.Float64bits(normalizeFloat(math.Float64frombits(cur)) + val)
		if m.bits.CompareAndSwap(cur, sum) {
			return
		}
	}
}

func (m *gauge) Reset(_ GaugeOptions) {
	m.bits.Store(float64BitsNaN)
}

func (m *gauge) Value() float64 {
	return math.Float64frombits(m.bits.Load())
}

type nullGauge struct{}

func (nullGauge) AppendPoints(dst []MetricPoint, _ *Desc) ([]MetricPoint, error) { return dst, nil }

func (nullGauge) Set(_ float64)        {}
func (nullGauge) Add(_ float64)        {}
func (nullGauge) Value() float64       { return 0.0 }
func (nullGauge) Reset(_ GaugeOptions) {}

func normalizeFloat(x float64) float64 {
	if math.IsNaN(x) {
		return 0
	}
	return x
}
