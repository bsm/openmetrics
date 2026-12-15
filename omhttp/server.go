package omhttp

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/bsm/openmetrics"
)

// DefaultDurationBuckets are the default request duration buckets in seconds,
// as recommended by the OpenTelemetry HTTP semantic conventions.
var DefaultDurationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.075, 0.1, 0.25, 0.5, 0.75, 1, 2.5, 5, 7.5, 10}

// A ServerOption configures InstrumentServer.
type ServerOption func(*serverConfig)

type serverConfig struct {
	buckets []float64
	route   func(*http.Request) string
}

// WithDurationBuckets sets the request duration buckets in seconds. The
// default is DefaultDurationBuckets.
func WithDurationBuckets(bounds []float64) ServerOption {
	return func(c *serverConfig) { c.buckets = bounds }
}

// WithRoute sets the function that returns the route label of a request. It
// is called after the request was served. The default is RoutePattern.
//
// Never return the raw URL path: every distinct value creates a new series,
// and clients choose the path.
func WithRoute(fn func(*http.Request) string) ServerOption {
	return func(c *serverConfig) { c.route = fn }
}

// RoutePattern returns the pattern that http.ServeMux matched, without the
// method: "/users/{id}" for a request to /users/42. It is empty for
// unmatched requests and for routers that do not set Request.Pattern.
//
// ServeMux sets the pattern on the request it gets. So it only reaches
// InstrumentServer if the middleware wraps the ServeMux directly: a
// middleware in between that copies the request (r.WithContext,
// http.StripPrefix) hides it, and every route then shares one series. Put
// such middleware outside InstrumentServer, or use WithRoute.
func RoutePattern(r *http.Request) string {
	if _, rest, ok := strings.Cut(r.Pattern, " "); ok {
		return rest
	}
	return r.Pattern
}

// InstrumentServer registers standard HTTP server metrics with reg (the
// default registry if nil) and returns a middleware that records them:
//
//	http_server_request_duration_seconds   histogram   method, route, code
//	http_server_response_body_bytes_total  counter     method, route, code
//	http_server_requests_in_flight         gauge
//
// The _count of the duration histogram is the number of requests. Methods
// other than the standard ones are recorded as "OTHER", because clients can
// send any method. An empty route is left out; see RoutePattern for where
// to put the middleware so the route is known. A request
// whose connection was hijacked (a WebSocket) is recorded with code 101 and
// the duration of the whole connection.
//
// Call it once per registry and reuse the middleware: a second call returns
// an openmetrics.ErrAlreadyRegistered error.
func InstrumentServer(reg *openmetrics.Registry, opts ...ServerOption) (func(http.Handler) http.Handler, error) {
	c := serverConfig{buckets: DefaultDurationBuckets, route: RoutePattern}
	for _, o := range opts {
		o(&c)
	}
	if reg == nil {
		reg = openmetrics.DefaultRegistry()
	}

	labels := []string{"method", "route", "code"}
	duration, err := reg.AddHistogram(openmetrics.Desc{
		Name:   "http_server_request_duration",
		Unit:   "seconds",
		Help:   "Duration of HTTP server requests.",
		Labels: labels,
	}, c.buckets)
	if err != nil {
		return nil, err
	}
	body, err := reg.AddCounter(openmetrics.Desc{
		Name:   "http_server_response_body",
		Unit:   "bytes",
		Help:   "Size of HTTP server response bodies.",
		Labels: labels,
	})
	if err != nil {
		return nil, err
	}
	inFlight, err := reg.AddGauge(openmetrics.Desc{
		Name: "http_server_requests_in_flight",
		Help: "Number of HTTP server requests being served.",
	})
	if err != nil {
		return nil, err
	}
	active := inFlight.With()
	active.Set(0) // show 0, not nothing, before the first request

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			active.Add(1)
			defer active.Add(-1)

			ww := NewResponseWriter(w, r.ProtoMajor)
			start := time.Now()
			next.ServeHTTP(ww, r)
			elapsed := time.Since(start)

			method, route, code := normalizeMethod(r.Method), c.route(r), statusCode(ww.Status())
			duration.With(method, route, code).Observe(elapsed.Seconds())
			body.With(method, route, code).Add(float64(ww.BytesWritten()))
		})
	}, nil
}

func normalizeMethod(m string) string {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodConnect, http.MethodOptions, http.MethodTrace:
		return m
	}
	return "OTHER"
}

// statusCodes holds the labels of all valid codes, so requests do not
// allocate one.
var statusCodes = func() (codes [600]string) {
	for i := 100; i < len(codes); i++ {
		codes[i] = strconv.Itoa(i)
	}
	return
}()

// statusCode returns the label for code. 0 means the handler wrote nothing,
// so net/http sent 200.
func statusCode(code int) string {
	if code == 0 {
		return "200"
	}
	if code > 0 && code < len(statusCodes) && statusCodes[code] != "" {
		return statusCodes[code]
	}
	return strconv.Itoa(code)
}
