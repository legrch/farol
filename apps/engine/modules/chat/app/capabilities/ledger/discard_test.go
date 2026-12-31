package ledger

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestDiscardEndsAPreview(t *testing.T) {
	discardPreview(t)
}

func discardPreview(t *testing.T) *Capability {
	t.Helper()
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, one))
	discarded, err := s.Discard(background, one)
	must(t, err)
	if discarded.Phase != operation.Acknowledged || discarded.HasResult {
		t.Fatal(discarded)
	}
	return s
}
