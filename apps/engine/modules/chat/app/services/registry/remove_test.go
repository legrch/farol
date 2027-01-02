package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestRemoveClosesTheTaskAndAnswersWithoutIt(t *testing.T) {
	w := opened(t)
	id := w.admit()
	closed := must[*RemoveResult](t)(w.s.Remove(background, RemoveCommand{
		ID:     id,
		TurnID: w.turnOf(id),
	}))
	if closed.Task != nil || closed.Revision != 2 || len(w.read().Tasks) != 0 || len(w.disk.held().Tasks) != 0 {
		t.Fatalf("%+v", closed)
	}
	_, err := w.s.Remove(background, RemoveCommand{
		ID:     id,
		TurnID: w.turnOf(id),
	})
	refused(t, err, domain.ErrConversationMissing)
}
