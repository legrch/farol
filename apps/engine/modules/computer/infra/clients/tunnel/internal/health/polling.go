//go:build unix

package health

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// The poll counters of the owned tunnel's /metrics. Only three series are read,
// as numbers: nothing here judges their age or keeps a label.

const (
	// MaximumMetricsBytes bounds a read of /metrics.
	MaximumMetricsBytes = 256 * 1024
	maximumMetricsLines = 4096
)

const metricsSpace = `\t\n\x0B\f\r \p{Z}\x{FEFF}`

var (
	metricLine   = regexp.MustCompile(`^([a-zA-Z_][a-zA-Z0-9_]*)(?:\{[^}]*\})?[` + metricsSpace + `]+([^` + metricsSpace + `]+)(?:[` + metricsSpace + `]|$)`)
	metricNumber = regexp.MustCompile(`^\+?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
)

// ParsePolling admits a series only when it appears exactly once: several are
// ambiguous, and neither the freshest nor a sum may become a positive.
func ParsePolling(data []byte) tunnel.Polling {
	var read tunnel.Polling
	if len(data) > MaximumMetricsBytes || !utf8.Valid(data) {
		return read
	}
	lines := strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n")
	if len(lines) > maximumMetricsLines {
		return read
	}
	series := map[string][]string{}
	for _, line := range lines {
		if found := metricLine.FindStringSubmatch(line); found != nil {
			series[found[1]] = append(series[found[1]], found[2])
		}
	}
	whole := func(name string, scale float64) *uint64 {
		values := series[name]
		if len(values) != 1 || !metricNumber.MatchString(values[0]) {
			return nil
		}
		number, err := strconv.ParseFloat(values[0], 64)
		if err != nil {
			return nil
		}
		converted := number
		if scale != 1 {
			converted = math.Floor(number * scale)
		}
		if converted != math.Trunc(converted) || converted < 0 || converted > maximumCount || (number > 0 && converted == 0) {
			return nil
		}
		value := uint64(converted)
		return &value
	}
	read.Cycles = whole("commands_poll_cycles_total", 1)
	read.Errors = whole("commands_poll_errors_total", 1)
	read.LastSuccessMillis = whole("commands_poll_last_successful_timestamp_seconds", 1000)
	return read
}
