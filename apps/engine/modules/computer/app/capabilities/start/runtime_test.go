package start

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestAStartOfUnknownFateIsRecordedAsUnknown(t *testing.T) {
	w, s := newWorld(t, "stopped")
	w.answers["start"] = "lost"
	outcome := run(t, s, connector.StartByOwner)
	if outcome.Status != connector.RecordUnknown || outcome.Code != string(domain.ErrConnectorUnknown) || !w.called("runtime:outcome_unknown") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
}

// A withdrawn start without a known end records nothing, which nothing could
// clear: the Stop decides closure. Until it is confirmed the process refuses.
func TestAWithdrawnStartOfUnknownEndIsSettledByTheStop(t *testing.T) {
	quit := func(_ *testing.T, w *world, _ *Capability) { w.closed = true }
	for name, c := range map[string]struct {
		answer string
		during func(*testing.T, *world, *Capability)
	}{
		"withdrawn":                  {"lost", withdraw},
		"a Quit no longer waits on":  {"", quit},
		"withdrawn, told as a value": {"unknown", withdraw},
	} {
		t.Run(name, func(t *testing.T) {
			w, s := newWorld(t, "stopped")
			w.answers["start"] = c.answer
			w.hooks["start"] = func() { c.during(t, w, s) }
			outcome := run(t, s, connector.StartByOwner)
			if outcome.Status != connector.RecordUnknown || outcome.Code != string(domain.ErrConnectorUnknown) || w.runtime(t) != nil {
				t.Fatal(outcome.Status, outcome.Code, w.calls())
			}
			w.closed = false
			clear(w.answers)
			clear(w.hooks)
			if again := run(t, s, connector.StartByOwner); again.Code != string(domain.ErrConnectorRunning) {
				t.Fatal(again.Status, again.Code)
			}
			w.answers["wait-stop"] = "fail"
			if repair := run(t, s, connector.RepairByOwner); repair.Code != string(domain.ErrConnectorStopUnconfirmed) {
				t.Fatal(repair.Status, repair.Code)
			}
			clear(w.answers)
			if _, end := s.halt(context.Background(), connector.EndedByLoss, new(connector.StartRevision)); end != haltConfirmed {
				t.Fatal("the stop was not confirmed", w.calls())
			}
			if next := run(t, w.service(), connector.StartByOwner); next.Status != connector.RecordDone {
				t.Fatal(next.Status, next.Code)
			}
		})
	}
}

// A step that failed before the client was started leaves no client: the start
// says so beside its answer, which is unknown after the open.
func TestAFailedStepBeforeTheClientSaysItIsGone(t *testing.T) {
	for step, code := range map[string]domain.ConnectorRefusal{
		"configure": domain.ErrConnectorConfigure,
		"doctor":    domain.ErrConnectorDoctor,
	} {
		w, s := newWorld(t, "stopped")
		w.answers[step] = "refused"
		if outcome := run(t, s, connector.StartByOwner); outcome.Status != connector.RecordUnknown || outcome.Code != string(code) || !outcome.Gone {
			t.Fatal(step, outcome.Status, outcome.Code, outcome.Gone, w.calls())
		}
	}
}
