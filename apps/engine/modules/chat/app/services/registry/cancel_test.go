package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// running is a service with one task whose page answers.
func running(t *testing.T) (*world, string) {
	t.Helper()
	w := opened(t)
	id := w.admit()
	w.run(id)
	return w, id
}

func TestCancelIssuesATicketAndWritesNothing(t *testing.T) {
	w, id := running(t)
	saves, revision := w.disk.saves, w.read().Revision
	result := must[*CancelTaskResult](t)(w.s.CancelTask(background, CancelTaskCommand{
		ID:     id,
		TurnID: w.turnOf(id),
	}))
	if result.Ticket == "" || result.Revision != revision || w.disk.saves != saves {
		t.Fatalf("%+v", result)
	}
	quiet := w.admit()
	_, err := w.s.CancelTask(background, CancelTaskCommand{
		ID:     quiet,
		TurnID: w.turnOf(quiet),
	})
	refused(t, err, domain.ErrIdle)
	_, err = w.s.CancelTask(background, CancelTaskCommand{
		ID:     "other",
		TurnID: "other",
	})
	refused(t, err, domain.ErrConversationMissing)
}
