package operation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestAcknowledgeAndDiscardEndAnOperation(t *testing.T) {
	s := discardPreview(t)
	must(t, prepare(s, other))
	must(t, intent(s, other))
	must(t, retain(s, other))
	done, err := s.Acknowledge(background, AcknowledgeCommand{ID: other})
	must(t, err)
	if done.Record.Phase != operation.Acknowledged || !done.Record.HasResult {
		t.Fatal(done.Record)
	}
}
