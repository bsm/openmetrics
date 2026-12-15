package openmetrics

import (
	"fmt"
	"slices"
	"strings"

	"github.com/bsm/openmetrics/internal/metro"
)

const helpMaxLen = 140

var (
	errHelpTooLong = fmt.Errorf("help is too long (maximum %d characters)", helpMaxLen)
)

// Desc contains the metric family description.
type Desc struct {
	// Name of the metric (required).
	Name string
	// Unit specifies MetricFamily units.
	Unit string
	// Help is a string and SHOULD be non-empty. It is used to give a brief
	// description of the MetricFamily for human consumption and SHOULD be short
	// enough to be used as a tooltip.
	Help string
	// Names of the labels that will be used with this metric (optional).
	Labels []string
}

// Validate validates the description.
func (d *Desc) Validate() error {
	// ensure name is ABNF valid
	if !isValidMetricName(d.Name) {
		return fmt.Errorf("metric name %q is invalid", d.Name)
	}

	// ensure name contains no ambiguous suffix
	for sfx := SuffixTotal; sfx < suffixTerminator-1; sfx++ {
		if str := sfx.String(); strings.HasSuffix(d.Name, str) {
			return fmt.Errorf("metric name %q contains a ambiguous suffix %q", d.Name, str)
		}
	}

	// ensure name contains no unit suffix
	if base, ok := strings.CutSuffix(d.Name, d.Unit); d.Unit != "" && ok && strings.HasSuffix(base, "_") {
		return fmt.Errorf("metric name %q must not include the unit", d.Name)
	}

	// ensure unit name is valid
	if !isValidMetricUnit(d.Unit) {
		return fmt.Errorf("unit %q is invalid", d.Unit)
	}

	// ensure help is valid
	if len(d.Help) > helpMaxLen {
		return errHelpTooLong
	} else if !isValidMetricHelp(d.Help) {
		return fmt.Errorf("help %q contains invalid characters", d.Help)
	}

	// ensure label names are valid and unique
	for i, name := range d.Labels {
		if !isValidLabelName(name) {
			return fmt.Errorf("label name %q is invalid", name)
		}
		if slices.Contains(d.Labels[i+1:], name) {
			return fmt.Errorf("label names contain duplicate %q", name)
		}
	}

	return nil
}

// FullName returns the full metric family name.
func (d *Desc) FullName() string {
	if d.Unit != "" {
		return d.Name + "_" + d.Unit
	}
	return d.Name
}

func (d *Desc) copyLabelValues(values []string) []string {
	newValues := make([]string, len(d.Labels))
	copy(newValues, values)
	return newValues
}

func (d *Desc) validateLabelValues(values []string) error {
	if need, got := len(d.Labels), len(values); got > need {
		return fmt.Errorf("metric %q requires %d label value(s)", d.Name, need)
	}

	for _, lv := range values {
		if !isValidLabelValue(lv) {
			return fmt.Errorf("invalid label value %q", lv)
		}
	}
	return nil
}

func (d *Desc) calcID() (id uint64) {
	id = metro.HashString(d.Name, id)
	id = metro.HashByte(term, id)
	id = metro.HashString(d.Unit, id)
	return
}

func (d *Desc) writeTo(bw *bufferedWriter, mtype MetricType) {
	bw.writeIntro("# TYPE ", d.Name, d.Unit, mtype.String(), false)
	if d.Unit != "" {
		bw.writeIntro("# UNIT ", d.Name, d.Unit, d.Unit, false)
	}
	if d.Help != "" {
		bw.writeIntro("# HELP ", d.Name, d.Unit, d.Help, true)
	}
}
