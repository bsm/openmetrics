package openmetrics

import (
	"bufio"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// bufferedWriter writes the text format. bufio.Writer keeps the first write
// error and turns every later write into a no-op, so the helpers below do not
// check errors: Registry.WriteTo gets the error from Flush.
type bufferedWriter struct {
	bufio.Writer
	tmp []byte // reused for number formatting (AvailableBuffer allocates when the buffer is nearly full)
}

// countingWriter counts the bytes that reach the underlying writer.
type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

var escaper = strings.NewReplacer("\n", `\n`, `"`, `\"`, `\`, `\\`)

func (w *bufferedWriter) writeIntro(prefix, name, unit, value string, escape bool) {
	_, _ = w.WriteString(prefix)
	w.writeName(name, unit, "")
	_ = w.WriteByte(' ')
	if escape {
		_, _ = escaper.WriteString(w, value)
	} else {
		_, _ = w.WriteString(value)
	}
	_ = w.WriteByte('\n')
}

func (w *bufferedWriter) writePoint(name, unit string, lns, lvs []string, pt *MetricPoint) {
	w.writeName(name, unit, pt.Suffix.String())
	w.writeLabels(lns, lvs, pt.Label)
	w.writeValue(pt.Value, time.Time{}, pt.Suffix == SuffixCreated)

	if pt.Exemplar != nil {
		_, _ = w.WriteString(" # ")
		w.writeExemplarLabels(pt.Exemplar.Labels)
		w.writeValue(pt.Exemplar.Value, pt.Exemplar.Timestamp, false)
	}
	_ = w.WriteByte('\n')
}

func (w *bufferedWriter) writeName(name, unit, suffix string) {
	_, _ = w.WriteString(name)
	if unit != "" {
		_ = w.WriteByte('_')
		_, _ = w.WriteString(unit)
	}
	_, _ = w.WriteString(suffix)
}

func (w *bufferedWriter) writeExemplarLabels(set LabelSet) {
	_ = w.WriteByte('{')
	first := true
	for _, label := range set {
		if !label.IsZero() {
			w.writeLabel(label.Name, label.Value, first)
			first = false
		}
	}
	_ = w.WriteByte('}')
}

func (w *bufferedWriter) writeLabels(lns, lvs []string, extra Label) {
	if extra.IsZero() && !slices.ContainsFunc(lvs, func(v string) bool { return v != "" }) {
		return
	}

	_ = w.WriteByte('{')
	first := true
	for i, name := range lns {
		if value := lvs[i]; value != "" {
			w.writeLabel(name, value, first)
			first = false
		}
	}
	if !extra.IsZero() {
		w.writeLabel(extra.Name, extra.Value, first)
	}
	_ = w.WriteByte('}')
}

func (w *bufferedWriter) writeLabel(name, value string, first bool) {
	if !first {
		_ = w.WriteByte(',')
	}
	_, _ = w.WriteString(name)
	_, _ = w.WriteString(`="`)
	_, _ = escaper.WriteString(w, value)
	_ = w.WriteByte('"')
}

func (w *bufferedWriter) writeValue(value float64, timestamp time.Time, isEpoch bool) {
	_ = w.WriteByte(' ')
	switch {
	case isEpoch:
		w.writeEpoch(value)
	case value == math.Trunc(value) && math.Abs(value) < 1<<53:
		// Whole numbers (counts, totals) are the most common values, and
		// AppendInt is ~6x faster than AppendFloat. 1e6 is written as 1000000.
		w.writeInt(int64(value))
	default:
		w.writeFloat(value, 'g', -1)
	}

	if !timestamp.IsZero() {
		_ = w.WriteByte(' ')
		w.writeEpoch(asEpoch(timestamp))
	}
}

func (w *bufferedWriter) writeEpoch(e float64) {
	if n := int(e*1e9) % 1e9; n == 0 {
		w.writeInt(int64(e))
	} else if n%1e6 == 0 {
		w.writeFloat(e, 'f', 3)
	} else {
		w.writeFloat(e, 'f', 6)
	}
}

// maxRounded is the largest value writeFloat rounds: up to here val*1e12
// stays below 2^53, so the rounding is exact.
const maxRounded = 1 << 53 / 1e12

func (w *bufferedWriter) writeFloat(val float64, format byte, precision int) {
	// Round to 12 decimals to hide float noise (0.1+0.2 is 0.30000000000000004).
	// Larger values are written as they are: rounding them changed the value
	// (1e17 became 9.999999999999998e+16) or overflowed (1e300 became +Inf).
	if math.Abs(val) <= maxRounded {
		val = math.Round(val*1e12) / 1e12
	}
	w.tmp = strconv.AppendFloat(w.tmp[:0], val, format, precision, 64)
	_, _ = w.Write(w.tmp)
}

func (w *bufferedWriter) writeInt(val int64) {
	w.tmp = strconv.AppendInt(w.tmp[:0], val, 10)
	_, _ = w.Write(w.tmp)
}
