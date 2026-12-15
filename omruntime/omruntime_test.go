package omruntime_test

import (
	"bytes"
	"errors"
	"regexp"
	"runtime"
	"testing"

	"github.com/bsm/openmetrics"
	"github.com/bsm/openmetrics/omruntime"
)

func TestRegister(t *testing.T) {
	reg := openmetrics.NewRegistry()
	if err := omruntime.Register(reg); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	var buf bytes.Buffer
	if _, err := reg.WriteTo(&buf); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	for _, pattern := range []string{
		`(?m)^go_goroutines [1-9]\d*$`,
		`(?m)^go_threads [1-9]\d*$`,
		`(?m)^go_sched_gomaxprocs_threads [1-9]\d*$`,
		`(?m)^go_memstats_heap_alloc_bytes [1-9]\d*$`,
		`(?m)^go_memstats_alloc_bytes_total [1-9]\d*$`,
		`(?m)^go_memstats_mallocs_total [1-9]\d*$`,
		`(?m)^go_gc_cycles_total \d+$`,
		`(?m)^go_info\{version="` + regexp.QuoteMeta(runtime.Version()) + `"\} 1$`,
	} {
		if !regexp.MustCompile(pattern).Match(buf.Bytes()) {
			t.Errorf("expected output to match %s, got:\n%s", pattern, buf.String())
		}
	}

	if err := omruntime.Register(reg); !errors.As(err, new(openmetrics.ErrAlreadyRegistered)) {
		t.Errorf("expected ErrAlreadyRegistered on a second call, got %v", err)
	}
}

func ExampleRegister() {
	reg := openmetrics.DefaultRegistry()
	if err := omruntime.Register(reg); err != nil {
		panic(err)
	}
}
