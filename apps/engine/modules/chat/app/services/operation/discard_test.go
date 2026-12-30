package operation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestDiscardEndsAPreview(t *testing.T) {
	discardPreview(t)
}

func discardPreview(t *testing.T) *Service {
	t.Helper()
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, one))
	discarded, err := s.Discard(background, DiscardCommand{ID: one})
	must(t, err)
	if discarded.Record.Phase != operation.Acknowledged || discarded.Record.HasResult {
		t.Fatal(discarded.Record)
	}
	return s
}
