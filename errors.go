package openmetrics

import (
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync/atomic"
)

// ErrorHandler handles errors.
type ErrorHandler func(error)

// WarnOnError implements the ErrorHandler interface and writes warnings to
// os.Stderr.
func WarnOnError(err error) {
	if file, line, ok := callerOutsidePackage(); ok {
		fmt.Fprintf(os.Stderr, "[openmetrics] %s (%s:%d)\n", err, file, line)
		return
	}
	fmt.Fprintf(os.Stderr, "[openmetrics] %s\n", err)
}

// PanicOnError implements the ErrorHandler interface and panics on errors.
func PanicOnError(err error) {
	panic(err)
}

// callerOutsidePackage returns the first caller outside this package, which
// is the user's line that caused the error, however deep the call is inside.
func callerOutsidePackage() (file string, line int, ok bool) {
	const pkgPrefix = "github.com/bsm/openmetrics."

	var pcs [16]uintptr
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
	for {
		f, more := frames.Next()
		if !strings.HasPrefix(f.Function, pkgPrefix) {
			return f.File, f.Line, f.File != ""
		}
		if !more {
			return "", 0, false
		}
	}
}

// errorReporter holds a metric's error handler. Metrics call it without
// holding their lock, so a handler may use the same metric or panic safely.
type errorReporter struct {
	fn atomic.Pointer[ErrorHandler]
}

// setErrorHandler sets the handler, WarnOnError if fn is nil.
func (e *errorReporter) setErrorHandler(fn ErrorHandler) {
	if fn == nil {
		fn = WarnOnError
	}
	e.fn.Store(&fn)
}

func (e *errorReporter) handleError(err error) {
	(*e.fn.Load())(err)
}
