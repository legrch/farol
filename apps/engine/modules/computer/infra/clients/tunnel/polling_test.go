//go:build unix

package tunnel

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func counted(value uint64) *uint64 { return &value }

// The rows of the desktop reader this replaced.
func TestPollingAdmitsOnlyUniqueSafeSeries(t *testing.T) {
	report := "commands_poll_cycles_total{private=\"never-return\"} 1e2\ncommands_poll_errors_total 3\n" +
		"commands_poll_last_successful_timestamp_seconds 1700000000.123\nsecret_metric{private=\"other\"} 7\n"
	want := tunnel.Polling{
		Cycles:            counted(100),
		Errors:            counted(3),
		LastSuccessMillis: counted(1700000000123),
	}
	if got := parsePolling([]byte(report)); !reflect.DeepEqual(got, want) {
		t.Fatalf("read %+v", got)
	}
	for name, document := range map[string]string{
		"nan":       "commands_poll_cycles_total NaN\n",
		"infinite":  "commands_poll_cycles_total +Inf\n",
		"negative":  "commands_poll_cycles_total -1\n",
		"fraction":  "commands_poll_cycles_total 1.1\n",
		"unsafe":    "commands_poll_cycles_total 9007199254740992\n",
		"word":      "commands_poll_cycles_total arbitrary\n",
		"overflow":  "commands_poll_cycles_total 1e400\n",
		"two":       "commands_poll_last_successful_timestamp_seconds{channel=\"old\"} 1\ncommands_poll_last_successful_timestamp_seconds{channel=\"new\"} 1700000000\n",
		"oversized": strings.Repeat("x", maximumMetricsBytes+1),
		"lines":     strings.Repeat("\n", maximumMetricsLines+1),
		"rounded":   "commands_poll_last_successful_timestamp_seconds 1e-100\n",
		"encoding":  "commands_poll_cycles_total 1\n\xff",
	} {
		if got := parsePolling([]byte(document)); got != (tunnel.Polling{}) {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestPollingReadsOnlyTheRunningTunnel(t *testing.T) {
	h := newHarness(t, "ready")
	if h.supervisor.Polling(context.Background()) != nil {
		t.Fatal("a read without a tunnel")
	}
	h.ready()
	generation := h.supervisor.State().RuntimeGeneration
	if got := h.supervisor.Polling(context.Background()); got == nil || *got != (tunnel.Polling{RuntimeGeneration: generation}) {
		t.Fatalf("a refused request: %+v", got)
	}
	h.metrics.Store("commands_poll_errors_total 2\n")
	got := h.supervisor.Polling(context.Background())
	if want := (&tunnel.Polling{
		RuntimeGeneration: generation,
		Errors:            counted(2),
	}); !reflect.DeepEqual(got, want) {
		t.Fatalf("read %+v", got)
	}
	must(t, h.supervisor.Stop())
	if h.supervisor.Polling(context.Background()) != nil {
		t.Fatal("a read after stop")
	}
}
