package start

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"testing"
)

// A recovery that an earlier client holds, at its halt or at its new start,
// leaves a runtime of unknown outcome for the Stop that finishes it, and hands
// over its count once.
func TestARecoveryThatMetAnEarlierClientLeavesItToBeSettled(t *testing.T) {
	for name, event := range map[string]string{"at its halt": "tunnel-stop", "at its start": "start"} {
		w, s, original := lost(t)
		w.answers[event] = "held"
		result := recovery(t, s, RecoverCommand{Original: original})
		if result.Status != Unknown || result.Code != client.TunnelEarlierClient || !settings.Unsettled(w.document) {
			t.Fatal(name, result.Status, result.Code, w.calls())
		}
		first, _ := s.Waited(context.Background(), WaitedCommand{})
		second, _ := s.Waited(context.Background(), WaitedCommand{})
		if first.Begun != 1 || second.Begun != 0 {
			t.Fatal(name, first.Begun, second.Begun)
		}
	}
}
