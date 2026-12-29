package operation_test

import (
	"testing"

	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestAcknowledgeAndDiscardEndAnOperation(t *testing.T) {
	s := discardPreview(t)
	must(t, prepare(s, shared, other))
	must(t, intent(s, shared, other))
	must(t, retain(s, shared, other))
	done, err := s.Acknowledge(background, service.AcknowledgeCommand{ID: other})
	must(t, err)
	if done.Record.Phase != operation.Acknowledged || !done.Record.HasResult || done.Record.Obligation() != operation.NoObligation {
		t.Fatal(done.Record)
	}
}
