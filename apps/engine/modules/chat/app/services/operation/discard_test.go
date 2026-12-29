package operation_test

import (
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestDiscardEndsAPreview(t *testing.T) {
	discardPreview(t)
}

func discardPreview(t *testing.T) *service.Service {
	t.Helper()
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, shared, one))
	discarded, err := s.Discard(background, service.DiscardCommand{ID: one})
	must(t, err)
	if discarded.Record.Phase != operation.Acknowledged || discarded.Record.HasResult {
		t.Fatal(discarded.Record)
	}
	return s
}
