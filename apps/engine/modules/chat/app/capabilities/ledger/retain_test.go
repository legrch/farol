package ledger

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestRetainAnswersTheStoredResult(t *testing.T) {
	d := profile(t)
	s, _ := d.opened()
	must(t, prepare(s, one))
	must(t, intent(s, one))
	result := operation.Result{
		State:  operation.OutcomeUnknown,
		Code:   "CHATGPT_TASK_ERROR",
		Deltas: 2,
	}
	kept, err := s.Retain(background, one, result, false)
	must(t, err)
	if kept.Result != result || !kept.HasResult || kept.Phase != operation.Retained {
		t.Fatal(kept)
	}
}
