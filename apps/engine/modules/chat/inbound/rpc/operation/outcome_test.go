package operation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// Unknown is never answered as refused, and an unclassified failure is left to
// the server, which reports it as unknown.
func TestAFailureKeepsItsKind(t *testing.T) {
	unknown, err := refusal(failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED"))
	if err != nil || unknown.Status != "unknown" || unknown.Code != "CHATGPT_TASK_JOURNAL_FAILED" {
		t.Fatal(unknown, err)
	}
	refused, err := refusal(failure.New(failure.Refused, "CHATGPT_TASK_PROMOTION_PENDING"))
	if err != nil || refused.Status != "refused" || refused.Code != "CHATGPT_TASK_PROMOTION_PENDING" {
		t.Fatal(refused, err)
	}
	other := errors.New("other")
	if out, err := refusal(other); out != nil || err != other {
		t.Fatal(out, err)
	}
}
