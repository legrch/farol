package operation_test

import (
	"testing"

	service "github.com/legrch/farol/modules/chat/app/services/operation"
	"github.com/legrch/farol/modules/chat/domain/operation"
)

func TestAcknowledgeAndDiscardEndAnOperation(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, shared, one))
	discarded, err := s.Discard(background, service.DiscardCommand{ID: one})
	must(t, err)
	if discarded.Record.Phase != operation.Acknowledged || discarded.Record.HasResult {
		t.Fatal(discarded.Record)
	}
	must(t, prepare(s, shared, other))
	must(t, intent(s, shared, other))
	must(t, retain(s, shared, other))
	done, err := s.Acknowledge(background, service.AcknowledgeCommand{ID: other})
	must(t, err)
	if done.Record.Phase != operation.Acknowledged || !done.Record.HasResult || done.Record.Obligation() != operation.NoObligation {
		t.Fatal(done.Record)
	}
}
