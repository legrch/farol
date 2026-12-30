package operation

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestRetainAnswersTheStoredResult(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, one))
	must(t, intent(s, one))
	result := operation.Result{State: operation.OutcomeUnknown, Code: "CHATGPT_TASK_ERROR", Deltas: 2}
	kept, err := s.Retain(background, RetainCommand{ID: one, Result: result})
	must(t, err)
	if kept.Record.Result != result || !kept.Record.HasResult || kept.Record.Phase != operation.Retained {
		t.Fatal(kept.Record)
	}
}
