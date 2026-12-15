package openmetrics

import (
	"math"
	"time"
	"unicode/utf8"
)

func isAlpha(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
}

func isDigit(r rune) bool {
	return (r >= '0' && r <= '9')
}

func isValidMetricName(s string) bool { return isValidName(s, true) }
func isValidLabelName(s string) bool  { return isValidName(s, false) }

// isValidName checks a metric (allowColon) or label name.
func isValidName(s string, allowColon bool) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		if isAlpha(r) || (allowColon && r == ':') {
			continue
		}
		if i > 0 && (isDigit(r) || r == '_') {
			continue
		}
		return false
	}
	return true
}

func isValidLabelValue(s string) bool {
	return utf8.ValidString(s)
}

func isValidMetricUnit(s string) bool {
	for _, r := range s {
		if isAlpha(r) || isDigit(r) || r == ':' || r == '_' {
			continue
		}
		return false
	}
	return true
}

func isValidMetricHelp(s string) bool {
	return utf8.ValidString(s)
}

// checkValue returns the matching error if val is negative, NaN or +Inf.
func checkValue(val float64, errNegative, errNaN, errInf error) error {
	switch {
	case val < 0:
		return errNegative
	case math.IsNaN(val):
		return errNaN
	case math.IsInf(val, 1):
		return errInf
	}
	return nil
}

func asEpoch(t time.Time) float64 {
	return float64(t.Unix()) + float64(t.Nanosecond())/1e9
}
