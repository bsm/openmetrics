package openmetrics

import "testing"

func TestMetricFamily_hashCollision(t *testing.T) {
	f := &metricFamily{
		desc:    Desc{Name: "foo", Labels: []string{"x"}},
		factory: func() (Metric, error) { return NewGauge(GaugeOptions{}), nil },
	}
	a, err := f.with("a")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	// Fake a collision: file the metric for "a" under the hash of "b" too.
	v, _ := f.metrics.Load(calculateLabelID(1, []string{"a"}))
	f.metrics.Store(calculateLabelID(1, []string{"b"}), v)

	b, err := f.with("b")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if a == b {
		t.Fatal("expected b to get its own metric, got the one of a")
	}
	if again, _ := f.with("a"); again != a {
		t.Fatal("expected a to keep its metric")
	}
	if again, _ := f.with("b"); again != b {
		t.Fatal("expected b to keep its metric")
	}
}
