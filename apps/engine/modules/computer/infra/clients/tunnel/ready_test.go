//go:build unix

package tunnel

import (
	"context"
	"net/http"
	"testing"
)

func TestReadyProbesOnlyTheCurrentTunnel(t *testing.T) {
	h := newHarness(t, "leave")
	if h.supervisor.Ready(context.Background()) {
		t.Fatal("ready without a tunnel")
	}
	h.ready()
	if !h.supervisor.Ready(context.Background()) {
		t.Fatal("the ready tunnel is not ready")
	}
	h.status.Store(http.StatusServiceUnavailable)
	if h.supervisor.Ready(context.Background()) {
		t.Fatal("ready on 503")
	}
	h.status.Store(http.StatusOK)
	// The client ends while its group still answers as before.
	h.write("leave", "")
	if !eventually(func() bool { return h.supervisor.State().Exit != nil }) {
		t.Fatal("no exit observed")
	}
	before := h.probed.Load()
	if h.supervisor.Ready(context.Background()) || h.probed.Load() != before {
		t.Fatal("an ended client was probed or reported ready")
	}
}
