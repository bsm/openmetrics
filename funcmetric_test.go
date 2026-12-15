package openmetrics_test

import (
	"errors"
	"reflect"
	"testing"

	. "github.com/bsm/openmetrics"
)

func TestRegistry_GaugeFunc(t *testing.T) {
	reg := NewConsistentRegistry(mockNow)
	queue := reg.GaugeFunc(Desc{Name: "queue_length", Labels: []string{"queue"}})
	queue.Set(func() float64 { return 3 }, "a")
	queue.Set(func() float64 { return 5 }, "b")
	queue.Set(func() float64 { return 7 }, "b") // replaces
	queue.Set(func() float64 { return 9 }, "c")
	queue.Set(nil, "c") // removes

	checkOutput(t, reg, `
		# TYPE queue_length gauge
		queue_length{queue="a"} 3
		queue_length{queue="b"} 7
		# EOF
	`)
}

func TestRegistry_CounterFunc(t *testing.T) {
	acc := new(errorCollector)
	reg := NewConsistentRegistry(mockNow)
	reg.OnError = acc.OnError

	total := 4.0
	waits := reg.CounterFunc(Desc{Name: "waits"})
	waits.Set(func() float64 { return total })

	checkOutput(t, reg, `
		# TYPE waits counter
		waits_total 4
		# EOF
	`)

	// A bad value is skipped and reported; the scrape goes on.
	total = -1
	checkOutput(t, reg, `
		# EOF
	`)
	if exp, got := []string{"counters must be monotonically non-decreasing"}, acc.Errors(); !reflect.DeepEqual(exp, got) {
		t.Fatalf("expected:\n\t%+v, got:\n\t%+v", exp, got)
	}
}

func TestErrAlreadyRegistered_Existing(t *testing.T) {
	reg := NewRegistry()
	first := reg.GaugeFunc(Desc{Name: "foo"})

	_, err := reg.AddGaugeFunc(Desc{Name: "foo"})
	e, ok := errors.AsType[ErrAlreadyRegistered](err)
	if !ok {
		t.Fatalf("expected ErrAlreadyRegistered, got %v", err)
	}
	if got, ok := e.Existing.(FuncFamily); !ok || got != first {
		t.Fatalf("expected the first family, got %#v", e.Existing)
	}
}
