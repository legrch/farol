package registry

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestRemoveClosesTheTaskAndAnswersWithoutIt(t *testing.T) {
	w := opened(t)
	w.thread("t")
	closed := must[*RemoveResult](t)(w.s.Remove(background, RemoveCommand{ID: "t", TurnID: w.turnOf("t")}))
	if closed.Task != nil || closed.Revision != 2 || len(w.read().Tasks) != 0 || len(w.disk.held().Tasks) != 0 {
		t.Fatalf("%+v", closed)
	}
	_, err := w.s.Remove(background, RemoveCommand{ID: "t", TurnID: w.turnOf("t")})
	refused(t, err, registry.ErrMissing)
}
