package omhttp

import (
	"compress/gzip"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/bsm/openmetrics"
)

// DefaultHandler is a short-cut for NewHandler(openmetrics.DefaultRegistry(), opts...).
func DefaultHandler(opts ...HandlerOption) http.Handler {
	return NewHandler(nil, opts...)
}

type handler struct {
	reg     *openmetrics.Registry
	onError openmetrics.ErrorHandler
}

// NewHandler inits a new handler.
func NewHandler(reg *openmetrics.Registry, opts ...HandlerOption) http.Handler {
	var c handlerConfig
	for _, o := range opts {
		o.update(&c)
	}

	if reg == nil {
		reg = openmetrics.DefaultRegistry()
	}

	var h http.Handler = handler{reg: reg, onError: c.onError}
	if skip := c.noCompression; !skip {
		h = withCompression(h)
	}
	if n := c.limitConcurrency; n > 0 {
		h = limitConcurrency(h, n)
	}
	return h
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Type", openmetrics.ContentType)

	n, err := h.reg.WriteTo(w)
	if err != nil && h.onError != nil {
		h.onError(err)
	}
	if err != nil && n == 0 {
		msg := "An internal error has occurred:\n\n" + err.Error()
		http.Error(w, msg, http.StatusInternalServerError)
	}
}

// ----------------------------------------------------------------------------

type handlerConfig struct {
	noCompression    bool
	limitConcurrency int
	onError          openmetrics.ErrorHandler
}

// A HandlerOption configures the handler.
type HandlerOption interface {
	update(*handlerConfig)
}

type inlineHandlerOption func(*handlerConfig)

func (f inlineHandlerOption) update(c *handlerConfig) { f(c) }

// NoCompression disables default compression of the response
// body based on Accept-Encoding request headers.
func NoCompression() HandlerOption {
	return inlineHandlerOption(func(c *handlerConfig) { c.noCompression = true })
}

// OnError sets a handler for errors while writing metrics, for example a
// client that went away mid-scrape. By default they are ignored; the client
// gets a 500 response if nothing was written yet.
func OnError(fn openmetrics.ErrorHandler) HandlerOption {
	return inlineHandlerOption(func(c *handlerConfig) { c.onError = fn })
}

// LimitConcurrency limits the number of concurrent requests that
// can be made to the handler. The endpoint will start responding
// with 503 Service Unavailable once this limit is exceeded.
func LimitConcurrency(n int) HandlerOption {
	return inlineHandlerOption(func(c *handlerConfig) { c.limitConcurrency = n })
}

// ----------------------------------------------------------------------------

func limitConcurrency(h http.Handler, n int) http.Handler {
	var concurrentRequests atomic.Int32

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		numRequests := int(concurrentRequests.Add(1))
		defer concurrentRequests.Add(-1)

		if numRequests > n {
			http.Error(w, "Number of concurrent requests was exceeded", http.StatusServiceUnavailable)
			return
		}

		h.ServeHTTP(w, r)
	})
}

const (
	headerVary            = "Vary"
	headerAcceptEncoding  = "Accept-Encoding"
	headerContentEncoding = "Content-Encoding"
)

func withCompression(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Add(headerVary, headerAcceptEncoding)

		if !acceptsGzip(r.Header.Values(headerAcceptEncoding)) {
			h.ServeHTTP(w, r)
			return
		}

		w.Header().Set(headerContentEncoding, "gzip")

		z := getGzipWriter(w)
		defer putGzipWriter(z)

		h.ServeHTTP(gzipResponseWriter{ResponseWriter: w, z: z}, r)
	})
}

// gzipWriterPool holds only gzip.Writers, never a request's ResponseWriter.
var gzipWriterPool sync.Pool

func getGzipWriter(w io.Writer) *gzip.Writer {
	if z, ok := gzipWriterPool.Get().(*gzip.Writer); ok {
		z.Reset(w)
		return z
	}
	z, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
	return z
}

func putGzipWriter(z *gzip.Writer) {
	_ = z.Close()
	z.Reset(io.Discard) // do not keep the finished response alive in the pool
	gzipWriterPool.Put(z)
}

type gzipResponseWriter struct {
	http.ResponseWriter
	z *gzip.Writer
}

func (w gzipResponseWriter) Write(b []byte) (int, error) {
	return w.z.Write(b)
}

// acceptsGzip reports whether the Accept-Encoding values list gzip with a
// quality above 0 ("gzip;q=0" means "not gzip").
func acceptsGzip(values []string) bool {
	for _, v := range values {
		for part := range strings.SplitSeq(v, ",") {
			coding, params, _ := strings.Cut(part, ";")
			if strings.EqualFold(strings.TrimSpace(coding), "gzip") {
				return !zeroQuality(params)
			}
		}
	}
	return false
}

func zeroQuality(params string) bool {
	for p := range strings.SplitSeq(params, ";") {
		if k, v, ok := strings.Cut(p, "="); ok && strings.EqualFold(strings.TrimSpace(k), "q") {
			q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
			return err == nil && q == 0
		}
	}
	return false
}
