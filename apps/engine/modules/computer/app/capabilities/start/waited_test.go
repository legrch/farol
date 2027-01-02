package start

import (
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// A recovery that an earlier client holds, at its halt or at its new start,
// leaves a runtime of unknown outcome for the Stop that finishes it, and hands
// over its count once.
func TestARecoveryThatMetAnEarlierClientLeavesItToBeSettled(t *testing.T) {
	for name, event := range map[string]string{
		"at its halt":  "tunnel-stop",
		"at its start": "start",
	} {
		w, s, original := lost(t)
		w.answers[event] = "held"
		result := recovery(t, s, original)
		if result.Status != connector.RecordUnknown || result.Code != clientport.TunnelEarlierClient || !settings.Unsettled(w.document) {
			t.Fatal(name, result.Status, result.Code, w.calls())
		}
		first := s.Waited()
		second := s.Waited()
		if first != 1 || second != 0 {
			t.Fatal(name, first, second)
		}
	}
}
