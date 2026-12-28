package update

import (
	"context"
	"errors"
	"fmt"
	"testing"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
)

// A command without a confirmed result is unknown, never a refusal: a refusal
// says that nothing ran.
func TestWhatAnUnconfirmedCommandAnswers(t *testing.T) {
	for _, row := range []struct {
		err          error
		status, code string
	}{
		{owner.ErrUnavailable, "unavailable", "update_unavailable"},
		{owner.ErrClosed, "unavailable", "update_closed"},
		{owner.ErrOccupied, "refused", "update_consumer_occupied"},
		{owner.ErrNotOpen, "refused", "update_not_open"},
		{owner.ErrPortsMismatch, "refused", "update_ports_mismatch"},
		{errNotOutstanding, "refused", "update_effect_not_outstanding"},
		{errMismatched, "refused", "update_answer_mismatched"},
		{errRequest, "refused", "invalid_ingress_request"},
		{owner.ErrFailed, "unknown", "update_command_failed"},
		{owner.ErrUnconfirmed, "unknown", "update_close_unconfirmed"},
		{fmt.Errorf("wrapped: %w", owner.ErrUnconfirmed), "unknown", "wrapped: update_close_unconfirmed"},
		{context.DeadlineExceeded, "unknown", "update_command_pending"},
		{context.Canceled, "unknown", "update_command_pending"},
	} {
		outcome, err := refusal(row.err)
		if err != nil || outcome.Status != row.status || outcome.Code != row.code || outcome.Data != nil {
			t.Error(row.err, outcome, err)
		}
	}
	if outcome, err := refusal(errors.New("private")); err == nil || outcome != nil {
		t.Error("an unclassified error invented an outcome", outcome)
	}

}

func TestACallThatEndedBeforeItsMethodIsCancelled(t *testing.T) {
	if err := ended(new(int)); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
