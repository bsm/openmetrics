// Package omruntime exposes Go runtime and build metrics.
//
// Metric names follow the Prometheus Go client (client_golang), so existing
// dashboards and alerts work unchanged. Values are read from runtime/metrics
// on every scrape, which does not stop the world (runtime.ReadMemStats does).
package omruntime

import (
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"slices"

	"github.com/bsm/openmetrics"
)

type source struct {
	desc openmetrics.Desc
	mt   openmetrics.MetricType
	read func() float64 // nil: not supported by this Go version
}

var (
	gauge   = openmetrics.GaugeType
	counter = openmetrics.CounterType
)

var sources = []source{
	{openmetrics.Desc{Name: "go_goroutines", Help: "Number of goroutines that currently exist."},
		gauge, sum("/sched/goroutines:goroutines")},
	{openmetrics.Desc{Name: "go_threads", Help: "Number of OS threads created."},
		gauge, threads},
	{openmetrics.Desc{Name: "go_sched_gomaxprocs", Unit: "threads", Help: "The current runtime.GOMAXPROCS setting."},
		gauge, sum("/sched/gomaxprocs:threads")},
	{openmetrics.Desc{Name: "go_memstats_sys", Unit: "bytes", Help: "Bytes of memory obtained from the OS."},
		gauge, sum("/memory/classes/total:bytes")},
	{openmetrics.Desc{Name: "go_memstats_heap_alloc", Unit: "bytes", Help: "Heap bytes allocated and still in use."},
		gauge, sum("/memory/classes/heap/objects:bytes")},
	{openmetrics.Desc{Name: "go_memstats_heap_inuse", Unit: "bytes", Help: "Heap bytes in in-use spans."},
		gauge, sum("/memory/classes/heap/objects:bytes", "/memory/classes/heap/unused:bytes")},
	{openmetrics.Desc{Name: "go_memstats_heap_idle", Unit: "bytes", Help: "Heap bytes waiting to be used."},
		gauge, sum("/memory/classes/heap/released:bytes", "/memory/classes/heap/free:bytes")},
	{openmetrics.Desc{Name: "go_memstats_heap_released", Unit: "bytes", Help: "Heap bytes released to the OS."},
		gauge, sum("/memory/classes/heap/released:bytes")},
	{openmetrics.Desc{Name: "go_memstats_heap_objects", Help: "Number of allocated heap objects."},
		gauge, sum("/gc/heap/objects:objects")},
	{openmetrics.Desc{Name: "go_memstats_stack_inuse", Unit: "bytes", Help: "Bytes in use by the stack allocator."},
		gauge, sum("/memory/classes/heap/stacks:bytes")},
	{openmetrics.Desc{Name: "go_memstats_next_gc", Unit: "bytes", Help: "Heap size target for the next GC cycle."},
		gauge, sum("/gc/heap/goal:bytes")},
	{openmetrics.Desc{Name: "go_memstats_alloc", Unit: "bytes", Help: "Total heap bytes allocated, even if freed."},
		counter, sum("/gc/heap/allocs:bytes")},
	{openmetrics.Desc{Name: "go_memstats_mallocs", Help: "Total number of heap objects allocated."},
		counter, sum("/gc/heap/allocs:objects", "/gc/heap/tiny/allocs:objects")},
	{openmetrics.Desc{Name: "go_memstats_frees", Help: "Total number of heap objects freed."},
		counter, sum("/gc/heap/frees:objects", "/gc/heap/tiny/allocs:objects")},
	{openmetrics.Desc{Name: "go_gc_cycles", Help: "Total number of completed GC cycles."},
		counter, sum("/gc/cycles/total:gc-cycles")},
}

// Register adds Go runtime and build metrics to reg (the default registry if
// nil):
//
//   - go_goroutines, go_threads, go_sched_gomaxprocs_threads
//   - go_memstats_*: heap and stack sizes, allocation and GC totals
//   - go_gc_cycles_total
//   - go_info{version}: the Go version
//   - go_build_info{path,version,checksum}: the main module, if the binary
//     has build information
//
// GC pause times (client_golang's go_gc_duration_seconds) are not included.
func Register(reg *openmetrics.Registry) error {
	if reg == nil {
		reg = openmetrics.DefaultRegistry()
	}

	for _, src := range sources {
		if src.read == nil {
			continue // dropped by a newer Go version; leave the metric out
		}

		add := reg.AddGaugeFunc
		if src.mt == openmetrics.CounterType {
			add = reg.AddCounterFunc
		}
		fam, err := add(src.desc)
		if err != nil {
			return err
		}
		fam.Set(src.read)
	}

	goInfo, err := reg.AddInfo(openmetrics.Desc{Name: "go", Help: "Information about the Go environment.", Labels: []string{"version"}})
	if err != nil {
		return err
	}
	goInfo.With(runtime.Version())

	if bi, ok := debug.ReadBuildInfo(); ok {
		buildInfo, err := reg.AddInfo(openmetrics.Desc{
			Name:   "go_build",
			Help:   "Build information about the main Go module.",
			Labels: []string{"path", "version", "checksum"},
		})
		if err != nil {
			return err
		}
		buildInfo.With(bi.Main.Path, bi.Main.Version, bi.Main.Sum)
	}
	return nil
}

// sum returns a function that reads the named runtime/metrics values (all
// uint64) and adds them up, or nil if this Go version lacks one of them.
func sum(names ...string) func() float64 {
	for _, name := range names {
		if !slices.ContainsFunc(metrics.All(), func(d metrics.Description) bool {
			return d.Name == name && d.Kind == metrics.KindUint64
		}) {
			return nil
		}
	}

	return func() float64 {
		// A new slice per call: scrapes can run at the same time.
		samples := make([]metrics.Sample, len(names))
		for i, name := range names {
			samples[i].Name = name
		}
		metrics.Read(samples)

		var total float64
		for _, s := range samples {
			total += float64(s.Value.Uint64())
		}
		return total
	}
}

// threads returns the number of OS threads created, as client_golang does.
func threads() float64 {
	n, _ := runtime.ThreadCreateProfile(nil)
	return float64(n)
}
