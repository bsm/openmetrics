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
	reg      *openmetrics.Registry
	onError  openmetrics.ErrorHandler
	compress bool
}

// NewHandler inits a new handler.
func NewHandler(reg *openmetrics.Registry, opts ...HandlerOption) http.Handler {
	c := handlerConfig{onError: func(error) {}}
	for _, o := range opts {
		o.update(&c)
	}

	if reg == nil {
		reg = openmetrics.DefaultRegistry()
	}

	var h http.Handler = handler{reg: reg, onError: c.onError, compress: !c.noCompression}
	if n := c.limitConcurrency; n > 0 {
		h = limitConcurrency(h, n)
	}
	return h
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	header := w.Header()
	header.Set("Content-Type", openmetrics.ContentType)
	if h.compress {
		header.Add(headerVary, headerAcceptEncoding)
	}

	var n int64
	var err error
	if h.compress && acceptsGzip(r.Header.Values(headerAcceptEncoding)) {
		header.Set(headerContentEncoding, "gzip")

		z := getGzipWriter(w)
		defer putGzipWriter(z)

		// gzip buffers: most bytes reach the client only on Close, so its
		// error (say, the client went away) counts as a write error too.
		if n, err = h.reg.WriteTo(z); err == nil {
			err = z.Close()
		}
	} else {
		n, err = h.reg.WriteTo(w)
	}

	if err != nil {
		h.onError(err)
	}
	if err != nil && n == 0 {
		header.Del(headerContentEncoding) // the error message is plain text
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
	return inlineHandlerOption(func(c *handlerConfig) {
		if fn != nil {
			c.onError = fn
		}
	})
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

// putGzipWriter returns z to the pool. It does not close z: closing writes
// the gzip trailer, which must not follow an error response.
func putGzipWriter(z *gzip.Writer) {
	z.Reset(io.Discard) // do not keep the finished response alive in the pool
	gzipWriterPool.Put(z)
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
