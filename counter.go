package openmetrics

import (
	"errors"
	"sync"
	"time"
)

// CounterFamily is a metric family of counters.
type CounterFamily interface {
	MetricFamily

	// With returns a Counter for the given label values.
	With(labelValues ...string) Counter
}

// ----------------------------------------------------------------------------

// CounterOptions configure Counter instances.
type CounterOptions struct {
	CreatedAt time.Time    // defaults to time.Now()
	OnError   ErrorHandler // defaults to WarnOnError
}

// Counter is an Metric.
type Counter interface {
	Metric

	// Add increments the total. Total MUST be monotonically non-decreasing over
	// time. Attempts to pass negative, NaN or infinity values will result in
	// errors.
	Add(val float64)

	// AddExemplar increments the total using an exemplar. Attempts to pass
	// negative, NaN or infinity values will result in an error. Invalid exemplars
	// will be silently discarded.
	AddExemplar(ex *Exemplar)

	// Reset resets the created time to now and the total to 0.
	Reset(CounterOptions)

	// Created returns the created time.
	Created() time.Time
	// Total returns the current total.
	Total() float64
	// Exemplar returns the most recent Exemplar. It is shared: do not modify it.
	Exemplar() *Exemplar
}

type counter struct {
	errorReporter
	total    float64
	created  time.Time
	exemplar *Exemplar

	mu sync.RWMutex
}

// NewCounter inits a new counter.
func NewCounter(opts CounterOptions) Counter {
	m := &counter{}
	m.Reset(opts)
	return m
}

func (m *counter) AppendPoints(dst []MetricPoint, _ *Desc) ([]MetricPoint, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return append(dst,
		MetricPoint{
			Suffix:   SuffixTotal,
			Value:    m.total,
			Exemplar: m.exemplar,
		},
		MetricPoint{
			Suffix: SuffixCreated,
			Value:  asEpoch(m.created),
		},
	), nil
}

func (m *counter) Add(val float64) {
	if err := checkValue(val, errCounterNegative, errCounterNaN, errCounterInf); err != nil {
		m.handleError(err)
		return
	}

	m.mu.Lock()
	m.total += val
	m.mu.Unlock()
}

func (m *counter) AddExemplar(ex *Exemplar) {
	if err := checkValue(ex.Value, errCounterNegative, errCounterNaN, errCounterInf); err != nil {
		m.handleError(err)
		return
	}

	if err := ex.Validate(); err != nil {
		m.handleError(err)
		m.Add(ex.Value)
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	m.exemplar = ex.clone()
	m.total += ex.Value
}

func (m *counter) Reset(opts CounterOptions) {
	m.mu.Lock()
	defer m.mu.Unlock()

	m.total = 0
	m.created = opts.CreatedAt
	m.setErrorHandler(opts.OnError)
	m.exemplar = nil

	if m.created.IsZero() {
		m.created = time.Now()
	}
}

func (m *counter) Created() time.Time {
	m.mu.RLock()
	v := m.created
	m.mu.RUnlock()
	return v
}

func (m *counter) Total() float64 {
	m.mu.RLock()
	v := m.total
	m.mu.RUnlock()
	return v
}

func (m *counter) Exemplar() *Exemplar {
	m.mu.RLock()
	x := m.exemplar
	m.mu.RUnlock()
	return x
}

type nullCounter struct{}

func (nullCounter) AppendPoints(dst []MetricPoint, _ *Desc) ([]MetricPoint, error) { return dst, nil }

func (nullCounter) Add(_ float64)           {}
func (nullCounter) AddExemplar(_ *Exemplar) {}
func (nullCounter) Reset(_ CounterOptions)  {}
func (nullCounter) Created() time.Time      { return time.Time{} }
func (nullCounter) Total() float64          { return 0.0 }
func (nullCounter) Exemplar() *Exemplar     { return nil }

var (
	errCounterNegative = errors.New("counters must be monotonically non-decreasing")
	errCounterNaN      = errors.New("counters cannot accept NaN values")
	errCounterInf      = errors.New("counters cannot accept infinity values")
)
