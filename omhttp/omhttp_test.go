package omhttp_test

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/bsm/openmetrics/omhttp"
)

var mockTime = time.Unix(1515151515, 757575757)

func mockNow() time.Time { return mockTime }

func TestNewResponseWriter_flush(t *testing.T) {
	rec := httptest.NewRecorder()
	w := omhttp.NewResponseWriter(rec, 1)
	w.(http.Flusher).Flush()

	if exp, got := http.StatusOK, w.Status(); exp != got {
		t.Fatalf("expected: %v, got: %v", exp, got)
	}
	if err := http.NewResponseController(w).Flush(); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

// unwrapOnly is a middleware's writer that exposes nothing but Unwrap.
type unwrapOnly struct{ http.ResponseWriter }

func (u unwrapOnly) Unwrap() http.ResponseWriter { return u.ResponseWriter }

func TestNewResponseWriter_unwrap(t *testing.T) {
	rec := httptest.NewRecorder()
	w := omhttp.NewResponseWriter(unwrapOnly{rec}, 1)

	f, ok := w.(http.Flusher)
	if !ok {
		t.Fatal("expected a Flusher, found through Unwrap")
	}
	f.Flush()
	if !rec.Flushed {
		t.Fatal("expected the recorder to be flushed")
	}
	if exp, got := http.StatusOK, w.Status(); exp != got {
		t.Fatalf("expected: %v, got: %v", exp, got)
	}
	if _, ok := w.(http.Hijacker); ok {
		t.Fatal("expected no Hijacker: nothing in the chain supports it")
	}
}

// hijackable is a writer whose connection can be taken over.
type hijackable struct{ http.ResponseWriter }

func (hijackable) Hijack() (net.Conn, *bufio.ReadWriter, error) { return nil, nil, nil }

func TestNewResponseWriter_hijack(t *testing.T) {
	w := omhttp.NewResponseWriter(hijackable{httptest.NewRecorder()}, 1)
	if _, _, err := w.(http.Hijacker).Hijack(); err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if exp, got := http.StatusSwitchingProtocols, w.Status(); exp != got {
		t.Fatalf("expected: %v, got: %v", exp, got)
	}
}

func TestNewResponseWriter_informational(t *testing.T) {
	rec := httptest.NewRecorder()
	w := omhttp.NewResponseWriter(rec, 1)
	w.WriteHeader(http.StatusEarlyHints)
	w.WriteHeader(http.StatusNotFound)

	if exp, got := http.StatusNotFound, w.Status(); exp != got {
		t.Fatalf("expected: %v, got: %v", exp, got)
	}
}
