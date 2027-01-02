package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func TestEditRenamesOrPins(t *testing.T) {
	w := opened(t)
	a, b := w.admit(), w.admit()
	label, on := " Renamed ", true
	renamed := must[*EditResult](t)(w.s.Edit(background, EditCommand{
		ID:     a,
		TurnID: w.turnOf(a),
		Label:  &label,
	}))
	pinned := must[*EditResult](t)(w.s.Edit(background, EditCommand{
		ID:     b,
		TurnID: w.turnOf(b),
		Pinned: &on,
	}))
	if renamed.Task.Label != "Renamed" || !pinned.Task.Pinned {
		t.Fatalf("%+v %+v", renamed.Task, pinned.Task)
	}
	if state := w.read(); state.Tasks[0].ID != b || w.disk.held().Tasks[0].ID != b {
		t.Fatalf("%+v", state)
	}
	for _, cmd := range []EditCommand{{
		ID:     a,
		TurnID: w.turnOf(a),
	}, {
		ID:     a,
		TurnID: w.turnOf(a),
		Label:  &label,
		Pinned: &on,
	}} {
		_, err := w.s.Edit(background, cmd)
		refused(t, err, domain.ErrConversationValue)
	}
}
