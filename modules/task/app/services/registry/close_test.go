package registry

import (
	"testing"

	"github.com/legrch/farol/modules/task/domain/registry"
)

func TestCloseRemovesTheTaskAndAnswersWithoutIt(t *testing.T) {
	w := opened(t)
	w.thread("t")
	closed := must[*CloseResult](t)(w.s.Close(background, CloseCommand{ID: "t"}))
	if closed.Task != nil || closed.Revision != 2 || len(w.read().Tasks) != 0 || len(w.disk.held().Tasks) != 0 {
		t.Fatalf("%+v", closed)
	}
	_, err := w.s.Close(background, CloseCommand{ID: "t"})
	refused(t, err, registry.ErrMissing)
}
