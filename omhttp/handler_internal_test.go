package omhttp

import "testing"

func TestAcceptsGzip(t *testing.T) {
	examples := []struct {
		values []string
		exp    bool
	}{
		{nil, false},
		{[]string{"gzip"}, true},
		{[]string{"deflate, GZIP;q=0.5"}, true},
		{[]string{"br", "gzip"}, true},
		{[]string{"gzip;q=0"}, false},
		{[]string{"gzip; q=0.000"}, false},
		{[]string{"x-gzip"}, false},
		{[]string{"br;q=1, gzip;q=0, *"}, false},
	}
	for i, x := range examples {
		if got := acceptsGzip(x.values); got != x.exp {
			t.Errorf("[%d] %q: expected %v, got %v", i, x.values, x.exp, got)
		}
	}
}
