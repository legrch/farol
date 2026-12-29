package custody

import (
	"context"
	"testing"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func TestClearWithdrawsOnlyThisAttemptsMark(t *testing.T) {
	clear := func(s *Service, separate bool) Outcome {
		out, err := s.Clear(context.Background(), ClearCommand{Scope: asked(), Separate: separate})
		if err != nil {
			t.Fatal(err)
		}
		return out.Outcome
	}
	s, f := service(t)
	want(t, clear(s, false), Done, "")
	want(t, claim(t, s, ClaimCommand{Scope: asked()}), Done, "")
	f.calls = nil
	want(t, clear(s, true), Done, "")
	if len(f.calls) != 0 {
		t.Fatal("a separate check cleared the earlier mark", f.calls)
	}
	f.answers["clear"] = connector.RecordRefused
	want(t, clear(s, false), Unknown, "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN")
	delete(f.answers, "clear")
	want(t, clear(s, false), Done, "")
	if f.document.Flag("setup.connect.outcomeUnknown") {
		t.Fatal("the mark stands")
	}
	f.document = f.document.With("computer.generation", uint64(4))
	want(t, clear(s, false), Refused, "CONNECTOR_APP_VERIFICATION_STATE_CHANGED")
}
