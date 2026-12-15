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
	"runtime/pprof"

	"github.com/bsm/openmetrics"
)

// sources maps each metric to the runtime/metrics values it adds up.
type source struct {
	desc    openmetrics.Desc
	counter bool
	names   []string
}

var sources = []source{
	{desc: openmetrics.Desc{Name: "go_goroutines", Help: "Number of goroutines that currently exist."},
		names: []string{"/sched/goroutines:goroutines"}},
	{desc: openmetrics.Desc{Name: "go_sched_gomaxprocs", Unit: "threads", Help: "The current runtime.GOMAXPROCS setting."},
		names: []string{"/sched/gomaxprocs:threads"}},
	{desc: openmetrics.Desc{Name: "go_memstats_sys", Unit: "bytes", Help: "Bytes of memory obtained from the OS."},
		names: []string{"/memory/classes/total:bytes"}},
	{desc: openmetrics.Desc{Name: "go_memstats_heap_alloc", Unit: "bytes", Help: "Heap bytes allocated and still in use."},
		names: []string{"/memory/classes/heap/objects:bytes"}},
	{desc: openmetrics.Desc{Name: "go_memstats_heap_inuse", Unit: "bytes", Help: "Heap bytes in in-use spans."},
		names: []string{"/memory/classes/heap/objects:bytes", "/memory/classes/heap/unused:bytes"}},
	{desc: openmetrics.Desc{Name: "go_memstats_heap_idle", Unit: "bytes", Help: "Heap bytes waiting to be used."},
		names: []string{"/memory/classes/heap/released:bytes", "/memory/classes/heap/free:bytes"}},
	{desc: openmetrics.Desc{Name: "go_memstats_heap_released", Unit: "bytes", Help: "Heap bytes released to the OS."},
		names: []string{"/memory/classes/heap/released:bytes"}},
	{desc: openmetrics.Desc{Name: "go_memstats_heap_objects", Help: "Number of allocated heap objects."},
		names: []string{"/gc/heap/objects:objects"}},
	{desc: openmetrics.Desc{Name: "go_memstats_stack_inuse", Unit: "bytes", Help: "Bytes in use by the stack allocator."},
		names: []string{"/memory/classes/heap/stacks:bytes"}},
	{desc: openmetrics.Desc{Name: "go_memstats_next_gc", Unit: "bytes", Help: "Heap size target for the next GC cycle."},
		names: []string{"/gc/heap/goal:bytes"}},
	{desc: openmetrics.Desc{Name: "go_memstats_alloc", Unit: "bytes", Help: "Total heap bytes allocated, even if freed."},
		counter: true, names: []string{"/gc/heap/allocs:bytes"}},
	{desc: openmetrics.Desc{Name: "go_memstats_mallocs", Help: "Total number of heap objects allocated."},
		counter: true, names: []string{"/gc/heap/allocs:objects", "/gc/heap/tiny/allocs:objects"}},
	{desc: openmetrics.Desc{Name: "go_memstats_frees", Help: "Total number of heap objects freed."},
		counter: true, names: []string{"/gc/heap/frees:objects", "/gc/heap/tiny/allocs:objects"}},
	{desc: openmetrics.Desc{Name: "go_gc_cycles", Help: "Total number of completed GC cycles."},
		counter: true, names: []string{"/gc/cycles/total:gc-cycles"}},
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

	supported := make(map[string]bool)
	for _, d := range metrics.All() {
		supported[d.Name] = true
	}

	for _, src := range sources {
		if !allSupported(supported, src.names) {
			continue // dropped by a newer Go version; leave the metric out
		}

		add := reg.AddGaugeFunc
		if src.counter {
			add = reg.AddCounterFunc
		}
		fam, err := add(src.desc)
		if err != nil {
			return err
		}
		fam.Set(readSum(src.names))
	}

	threads, err := reg.AddGaugeFunc(openmetrics.Desc{Name: "go_threads", Help: "Number of OS threads created."})
	if err != nil {
		return err
	}
	threadCreate := pprof.Lookup("threadcreate")
	threads.Set(func() float64 { return float64(threadCreate.Count()) })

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

func allSupported(supported map[string]bool, names []string) bool {
	for _, name := range names {
		if !supported[name] {
			return false
		}
	}
	return true
}

// readSum returns a function that reads the named values and adds them up.
func readSum(names []string) func() float64 {
	return func() float64 {
		// A new slice per call: scrapes can run at the same time.
		samples := make([]metrics.Sample, len(names))
		for i, name := range names {
			samples[i].Name = name
		}
		metrics.Read(samples)

		var sum float64
		for _, s := range samples {
			switch s.Value.Kind() {
			case metrics.KindUint64:
				sum += float64(s.Value.Uint64())
			case metrics.KindFloat64:
				sum += s.Value.Float64()
			}
		}
		return sum
	}
}
