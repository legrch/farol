package start

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// An unknown open or configuration is recorded whether or not it was withdrawn,
// as the desktop records it.
func TestAWithdrawnOpenOrConfigurationOfUnknownEndIsRecorded(t *testing.T) {
	for _, step := range []string{"open", "configure"} {
		t.Run(step, func(t *testing.T) {
			w, s := newWorld(t, "stopped")
			w.answers[step] = "lost"
			w.hooks[step] = func() { withdraw(t, w, s) }
			outcome := run(t, s, connector.StartByOwner)
			if outcome.Status != connector.RecordUnknown || outcome.Code != string(domain.ErrConnectorUnknown) {
				t.Fatal(outcome.Status, outcome.Code)
			}
			w.events = nil
			clear(w.answers)
			clear(w.hooks)
			next := run(t, w.service(), connector.StartByOwner)
			if next.Status != connector.RecordRefused || next.Code != string(domain.ErrConnectorUnknown) || w.called("open") {
				t.Fatal(next.Status, next.Code, w.calls())
			}
		})
	}
}

func TestAnOpenNobodyClassifiedIsUnknown(t *testing.T) {
	for _, answer := range []string{"bare", "crossed"} {
		w, s := newWorld(t, "stopped")
		w.answers["open"] = answer
		outcome := run(t, s, connector.StartByOwner)
		request := w.opened[0]
		// The attempt keeps its identities; it is never permission to open again.
		want := connection.Attempt{
			RequestID:   request.RequestID,
			OperationID: request.OperationID,
			Unknown:     true,
		}
		if outcome.Status != connector.RecordUnknown || outcome.Code != string(domain.ErrConnectorUnknown) ||
			outcome.Attempt == nil || *outcome.Attempt != want || len(w.opened) != 1 {
			t.Fatal(answer, outcome.Status, outcome.Code, outcome.Attempt)
		}
		runtime := w.runtime(t)
		if runtime == nil || runtime.State != connector.RuntimeUnknown ||
			runtime.RuntimeGeneration != connector.LostOpenGeneration(request.RequestID, request.OperationID) {
			t.Fatal(answer, runtime)
		}
	}
}
