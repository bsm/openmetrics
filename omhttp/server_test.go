package omhttp_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/bsm/openmetrics"
	"github.com/bsm/openmetrics/omhttp"
)

func TestInstrumentServer(t *testing.T) {
	reg := openmetrics.NewConsistentRegistry(mockNow)
	middleware, err := omhttp.InstrumentServer(reg, omhttp.WithDurationBuckets([]float64{60}))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /users/{id}", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "hello")
	})
	h := middleware(mux)
	for _, target := range []string{"/users/1", "/users/2", "/missing"} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", target, nil))
	}
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("BREW", "/users/1", nil))

	var buf bytes.Buffer
	if _, err := reg.WriteTo(&buf); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	for _, line := range []string{
		`http_server_request_duration_seconds_count{method="GET",route="/users/{id}",code="200"} 2`,
		`http_server_request_duration_seconds_bucket{method="GET",route="/users/{id}",code="200",le="60"} 2`,
		`http_server_request_duration_seconds_count{method="GET",code="404"} 1`,
		`http_server_request_duration_seconds_count{method="OTHER",code="405"} 1`,
		`http_server_response_body_bytes_total{method="GET",route="/users/{id}",code="200"} 10`,
		`http_server_requests_in_flight 0`,
	} {
		if !strings.Contains(buf.String(), line+"\n") {
			t.Errorf("expected output to contain %q, got:\n%s", line, buf.String())
		}
	}

	if _, err := omhttp.InstrumentServer(reg); !errors.As(err, new(openmetrics.ErrAlreadyRegistered)) {
		t.Errorf("expected ErrAlreadyRegistered on a second call, got %v", err)
	}
}

func TestNewHandler_onError(t *testing.T) {
	reg := openmetrics.NewConsistentRegistry(mockNow)
	reg.Gauge(openmetrics.Desc{Name: "foo"}).With().Set(1)

	var got error
	h := omhttp.NewHandler(reg, omhttp.NoCompression(), omhttp.OnError(func(err error) { got = err }))
	h.ServeHTTP(failingWriter{httptest.NewRecorder()}, httptest.NewRequest("GET", "/metrics", nil))

	if got == nil || got.Error() != "broken pipe" {
		t.Fatalf("expected broken pipe, got %v", got)
	}
}

type failingWriter struct{ http.ResponseWriter }

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("broken pipe") }
