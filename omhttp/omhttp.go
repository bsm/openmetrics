package omhttp

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"time"
)

// InstrumentFunc is called after each request with the response status, the
// number of body bytes written and the time taken.
type InstrumentFunc func(req *http.Request, status, bytes int, elapsed time.Duration)

// Instrument returns request instrumentation a middleware.
func Instrument(fn InstrumentFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww := NewResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			next.ServeHTTP(ww, r)
			fn(r, ww.Status(), ww.BytesWritten(), time.Since(start))
		})
	}
}

// The work is derived from Chi's middleware, source:
// https://github.com/go-chi/chi/blob/master/middleware/wrap_writer.go

// ResponseWriter is a proxy around an http.ResponseWriter with support for instrumentation.
type ResponseWriter interface {
	http.ResponseWriter
	// Status returns the HTTP status of the request, or 0 if one has not
	// yet been sent. It is 101 after a successful Hijack without a status.
	Status() int
	// BytesWritten returns the total number of bytes sent to the client.
	BytesWritten() int
}

// NewResponseWriter creates a proxy around a http.ResponseWriter. It exposes
// http.Flusher and http.Hijacker when w, or a writer w wraps (see
// http.ResponseController), supports them; io.ReaderFrom only when w itself
// does, so a ReadFrom never skips a middleware's Write. protoMajor is no
// longer needed and is ignored.
func NewResponseWriter(w http.ResponseWriter, protoMajor int) ResponseWriter {
	canFlush := supports[http.Flusher](w) || supports[interface{ FlushError() error }](w)
	canHijack := supports[http.Hijacker](w)
	_, canReadFrom := w.(io.ReaderFrom)

	rw := responseWriter{ResponseWriter: w}
	switch {
	case canFlush && canHijack && canReadFrom:
		return &flushHijackReadFromResponseWriter{rw}
	case canFlush && canHijack:
		return &flushHijackResponseWriter{rw}
	case canHijack:
		return &hijackResponseWriter{rw}
	case canFlush:
		return &flushResponseWriter{rw}
	}
	return &rw
}

// maxUnwrap caps how deep supports follows Unwrap, in case a chain loops.
const maxUnwrap = 32

// supports reports whether w, or a writer it wraps, implements T.
func supports[T any](w http.ResponseWriter) bool {
	for range maxUnwrap {
		if _, ok := w.(T); ok {
			return true
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		w = u.Unwrap()
	}
	return false
}

type responseWriter struct {
	http.ResponseWriter
	code  int // 0 until the final status is sent
	bytes int
}

func (rw *responseWriter) WriteHeader(code int) {
	if rw.code != 0 {
		return
	}
	// Informational codes (such as 103 Early Hints) come before the final
	// status, so pass them on without recording them.
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		rw.ResponseWriter.WriteHeader(code)
		return
	}
	rw.code = code
	rw.ResponseWriter.WriteHeader(code)
}

func (rw *responseWriter) Write(buf []byte) (int, error) {
	rw.maybeWriteHeader()

	n, err := rw.ResponseWriter.Write(buf)
	rw.bytes += n
	return n, err
}

func (rw *responseWriter) maybeWriteHeader() {
	if rw.code == 0 {
		rw.WriteHeader(http.StatusOK)
	}
}

func (rw *responseWriter) Status() int       { return rw.code }
func (rw *responseWriter) BytesWritten() int { return rw.bytes }

// Unwrap returns the original http.ResponseWriter, so http.ResponseController
// can reach features this wrapper does not expose.
func (rw *responseWriter) Unwrap() http.ResponseWriter { return rw.ResponseWriter }

// flush sends a 200 status first if none was sent yet, as net/http does, so
// Status reports what the client got. The controller finds the flusher
// through any wrappers.
func (rw *responseWriter) flush() error {
	rw.maybeWriteHeader()
	return http.NewResponseController(rw.ResponseWriter).Flush()
}

// hijack records 101 Switching Protocols when the handler takes over the
// connection without sending a status (as WebSocket libraries do), so the
// request is not counted as a 200.
func (rw *responseWriter) hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buf, err := http.NewResponseController(rw.ResponseWriter).Hijack()
	if err == nil && rw.code == 0 {
		rw.code = http.StatusSwitchingProtocols
	}
	return conn, buf, err
}

type flushResponseWriter struct{ responseWriter }

func (w *flushResponseWriter) Flush()            { _ = w.flush() }
func (w *flushResponseWriter) FlushError() error { return w.flush() }

type hijackResponseWriter struct{ responseWriter }

func (w *hijackResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) { return w.hijack() }

type flushHijackResponseWriter struct{ responseWriter }

func (w *flushHijackResponseWriter) Flush()            { _ = w.flush() }
func (w *flushHijackResponseWriter) FlushError() error { return w.flush() }

func (w *flushHijackResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) { return w.hijack() }

type flushHijackReadFromResponseWriter struct{ responseWriter }

func (w *flushHijackReadFromResponseWriter) Flush()            { _ = w.flush() }
func (w *flushHijackReadFromResponseWriter) FlushError() error { return w.flush() }

func (w *flushHijackReadFromResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	return w.hijack()
}

func (w *flushHijackReadFromResponseWriter) ReadFrom(r io.Reader) (int64, error) {
	w.maybeWriteHeader()

	n, err := w.ResponseWriter.(io.ReaderFrom).ReadFrom(r)
	w.bytes += int(n)
	return n, err
}
