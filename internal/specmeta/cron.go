package specmeta

import (
	"strconv"
	"strings"
)

// cronFieldRanges are the inclusive [min,max] bounds of the five classic cron
// fields: minute, hour, day of month, month, day of week (0 and 7 are Sunday).
var cronFieldRanges = [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}

// IsCronExpression reports whether expr is a five-field cron schedule built
// only from numbers, "*", ranges ("a-b"), steps ("a/n", "*/n") and lists
// ("a,b"): the subset every bridge scheduler (Hangfire cron strings, systemd
// timers, cloud schedulers) accepts. Named fields ("jan", "@daily") are
// rejected on purpose — one grammar, checked once here instead of per bridge.
func IsCronExpression(expr string) bool {
	fields := strings.Fields(expr)
	if len(fields) != len(cronFieldRanges) {
		return false
	}
	for i, field := range fields {
		if !isCronField(field, cronFieldRanges[i][0], cronFieldRanges[i][1]) {
			return false
		}
	}
	return true
}

func isCronField(field string, fieldMin, fieldMax int) bool {
	for part := range strings.SplitSeq(field, ",") {
		if part == "" {
			return false
		}
		base, step, hasStep := strings.Cut(part, "/")
		if hasStep {
			n, err := strconv.Atoi(step)
			if err != nil || n < 1 {
				return false
			}
		}
		if base == "*" {
			continue
		}
		lo, hi, hasRange := strings.Cut(base, "-")
		if !hasRange {
			if !isCronNumber(lo, fieldMin, fieldMax) {
				return false
			}
			continue
		}
		if !isCronNumber(lo, fieldMin, fieldMax) || !isCronNumber(hi, fieldMin, fieldMax) {
			return false
		}
		loN, _ := strconv.Atoi(lo)
		hiN, _ := strconv.Atoi(hi)
		if loN > hiN {
			return false
		}
	}
	return true
}

func isCronNumber(s string, loBound, hiBound int) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(s)
	return err == nil && n >= loBound && n <= hiBound
}
