package prepared

import (
	"context"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

func granted(t *testing.T) (*Capability, *effects) {
	t.Helper()
	s, e := held(t)
	if got, err := submit(s); err != nil || !got.Granted {
		t.Fatal(got, err)
	}
	e.done = nil
	return s, e
}

func ended() capabilityport.PreparedEnd {
	address := "https://chatgpt.com/c/one"
	return capabilityport.PreparedEnd{
		ID:         one,
		State:      operation.Completed,
		Deltas:     3,
		Characters: 42,
		Page: &conversation.Shown{
			Routed:  true,
			Address: &address,
		},
	}
}

func TestAFinishedTaskIsKeptOnceAfterItsCopiesWent(t *testing.T) {
	s, e := granted(t)
	got, err := s.Finish(ctx, ended())
	if err != nil || !got.Removed || got.SavedErr != nil || got.RecordErr != nil {
		t.Fatal(got, err)
	}
	did(t, e, "remove", "keep "+one, "retain")
	if want := (operation.Result{
		State:       "completed",
		Deltas:      3,
		Characters:  42,
		Attachments: 1,
		Bytes:       1,
		Cleanup:     operation.Removed,
	}); e.ended != want {
		t.Fatal(e.ended)
	}
	if got.Saved == nil || got.Saved.State != "retained" || !got.Record.HasResult || !e.left.Routed || *e.left.Address != "https://chatgpt.com/c/one" {
		t.Fatal(got, e.left)
	}
	if again, err := s.Finish(ctx, ended()); err != ErrUnavailable || again != nil {
		t.Fatal(again, err)
	}
	did(t, e)
}

// Each of the three is tried whatever became of the others, and none again.
func TestAStepThatFailedDoesNotStopTheNext(t *testing.T) {
	s, e := granted(t)
	e.fail["remove"], e.fail["keep "+one], e.fail["retain"] = unknownStep, unknownStep, refusedStep
	command := ended()
	command.State, command.Code = operation.OutcomeUnknown, "CHATGPT_TASK_TIMEOUT"
	got, err := s.Finish(ctx, command)
	if err != nil || got.Removed || got.Saved != nil || got.SavedErr != unknownStep || got.RecordErr != refusedStep {
		t.Fatal(got, err)
	}
	did(t, e, "remove", "keep "+one, "retain")
	if e.ended.Cleanup != operation.PendingCleanup || e.ended.Code != "CHATGPT_TASK_TIMEOUT" {
		t.Fatal(e.ended)
	}
}

func TestAConversationThatMayNotChangeIsLeft(t *testing.T) {
	s, e := granted(t)
	command := ended()
	command.Page = nil
	got, err := s.Finish(ctx, command)
	if err != nil || got.Saved != nil || got.SavedErr != nil || got.RecordErr != nil {
		t.Fatal(got, err)
	}
	did(t, e, "remove", "retain")
}

func TestOnlyAPermittedTaskIsFinished(t *testing.T) {
	s, e := held(t)
	for _, id := range []string{one, other} {
		command := ended()
		command.ID = id
		if got, err := s.Finish(ctx, command); err != ErrUnavailable || got != nil {
			t.Fatal(id, got, err)
		}
	}
	did(t, e)
	// The preview stands.
	if got, err := submit(s); err != nil || !got.Granted {
		t.Fatal(got, err)
	}
}

// A page may run longer than a preview may be sent. No preparation takes the
// place of its task, and how it ended is kept.
func TestAPageThatOutlivesThePreviewIsFinished(t *testing.T) {
	s, e := granted(t)
	e.now, e.done = e.now.Add(task.Lifetime), nil
	if _, err := prepare(ctx, s, attach(other)); err != domain.ErrAttachmentPending {
		t.Fatal(err)
	}
	if _, err := prepare(ctx, s, readonly(other)); err != domain.ErrReadPending {
		t.Fatal(err)
	}
	did(t, e)
	if out, err := s.Finish(ctx, ended()); err != nil || !out.Removed || out.RecordErr != nil {
		t.Fatal(out, err)
	}
	prepared(t, s, attach(other))
}

type crossedLedger struct {
	*effects
}

func (l crossedLedger) Retain(ctx context.Context, params capabilityport.RetainLedgerParams) (operation.Record, error) {
	return l.effects.Retain(ctx, capabilityport.RetainLedgerParams{
		ID:             other,
		Result:         params.Result,
		BeforeDispatch: params.BeforeDispatch,
	})
}

func TestAnotherTasksReceiptCannotConfirmThisAnswer(t *testing.T) {
	s, e := granted(t)
	s.parts.Ledger = crossedLedger{e}
	got, err := s.Finish(ctx, ended())
	if err != nil || got.RecordErr != errUnconfirmed || got.Record != (operation.Record{}) {
		t.Fatal(got, err)
	}
	if again, err := s.Finish(ctx, ended()); again != nil || err != ErrUnavailable {
		t.Fatal(again, err)
	}
	did(t, e, "remove", "keep "+one, "retain")
}
