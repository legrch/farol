package probe

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestAnUnclassifiedFailureSaysThatNothingWasFound(t *testing.T) {
	outcome, err := refusal(errors.New("private"))
	if err != nil || outcome.Status != "unavailable" || outcome.Code != codex.ProbeFailed || outcome.Data != nil {
		t.Fatal(outcome, err)
	}
	if outcome, err := refusal(context.Canceled); outcome != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(outcome, err)
	}
	if !errors.Is(ended(nil), context.Canceled) {
		t.Fatal(ended(nil))
	}
}
