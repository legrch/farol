package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	ledgerrules "github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func TestRemoveAnswersWhatTheStoreProved(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		answer repo.SavedConversationWrite
		want   error
		kind   failure.Kind
		state  string
	}{
		{repo.SavedConversationWritten, nil, 0, "new"},
		{repo.SavedConversationRefused, ErrUnavailable, failure.Refused, "retained"},
		{repo.SavedConversationUnproven, ErrUnconfirmed, failure.Unknown, "unavailable"},
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		d.answer = row.answer
		got, err := service.Remove(ctx, RemoveCommand{})
		if row.want == nil {
			if err != nil || got.State != "new" || d.record != nil {
				t.Error(row.answer, got, err)
			}
		} else if got != nil || !errors.Is(err, row.want) || failure.Of(err) != row.kind {
			t.Error(row.answer, got, err)
		}
		known, err := service.Recover(ctx, RecoverCommand{})
		if err != nil || string(known.State) != row.state {
			t.Error(row.answer, known, err)
		}
	}
}

// The reset gives the unsettled operation up before the record goes, so the next
// start does not take it up again.
func TestRemoveDismissesTheSharedOperationFirst(t *testing.T) {
	ctx := context.Background()
	d := written(stored())
	d.shared = shared(ledgerrules.Intended, "")
	service, _ := recovered(t, d)
	if _, err := service.Remove(ctx, RemoveCommand{}); err != nil || d.record != nil || d.shared.dismissals != 1 {
		t.Fatal(err, d.record, d.shared.dismissals)
	}
	saves := d.saves
	if _, next := recovered(t, d); next != (RecoverResult{Known: told("new")}) || d.saves != saves {
		t.Error("the reset was undone", next)
	}
}

func TestRemoveKeepsTheRecordWhenTheOperationStays(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		undropped, want error
		after           conversation.View
	}{
		{failure.New(failure.Refused, "CHATGPT_TASK_JOURNAL_FAILED"), ErrUnavailable, "retained"},
		{failure.New(failure.Unknown, "CHATGPT_TASK_JOURNAL_FAILED"), ErrUnconfirmed, "unavailable"},
	} {
		d := written(stored())
		service, _ := recovered(t, d)
		d.shared.undropped = row.undropped
		got, err := service.Remove(ctx, RemoveCommand{})
		if got != nil || !errors.Is(err, row.want) || d.record == nil || d.saves != 0 {
			t.Error(row.after, got, err, d.saves)
		}
		if known, _ := service.Recover(ctx, RecoverCommand{}); known.State != row.after {
			t.Error(row.after, known)
		}
	}
}

// The dismissal is written before the record goes. Where the record then stays,
// something was written all the same, so the reset is not a refusal.
func TestRemoveIsUnconfirmedWhereTheRecordOutlivesTheDismissal(t *testing.T) {
	ctx := context.Background()
	for _, answer := range []repo.SavedConversationWrite{repo.SavedConversationRefused, repo.SavedConversationUnproven} {
		d := written(stored())
		d.shared = shared(ledgerrules.Intended, "")
		service, _ := recovered(t, d)
		d.answer = answer
		got, err := service.Remove(ctx, RemoveCommand{})
		if got != nil || !errors.Is(err, ErrUnconfirmed) || failure.Of(err) != failure.Unknown {
			t.Error(answer, got, err)
		}
		if known, err := service.Recover(ctx, RecoverCommand{}); err != nil || known.State != "unavailable" {
			t.Error(answer, known, err)
		}
	}
}

// The answer names the operation it gave up, so that the desktop forgets the
// result it holds of that one and of no other.
func TestRemoveNamesTheOperationItDismissed(t *testing.T) {
	ctx := context.Background()
	for _, row := range []struct {
		held ledger
		want string
	}{
		{shared(ledgerrules.Retained, ledgerrules.Completed), operation},
		{shared(ledgerrules.Prepared, ""), ""},
		{ledger{}, ""},
	} {
		d := written(stored())
		d.shared = row.held
		service, _ := recovered(t, d)
		got, err := service.Remove(ctx, RemoveCommand{})
		if err != nil || got.Dismissed != row.want {
			t.Error(row.held.held.Phase, got, err)
		}
	}
}
