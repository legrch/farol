//go:build unix

package tunnel

import (
	"context"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

func counted(value uint64) *uint64 { return &value }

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
