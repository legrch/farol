package conversation

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

// A record that is corrupt or unreadable and stays where it is, as one that
// could not be set aside does, is not one that is absent: the start says why,
// and the run neither reads it again nor writes over it.
func TestAnUnreadRecordIsNotAbsent(t *testing.T) {
	for _, row := range []struct {
		cause, want error
		code        string
	}{
		{repo.ErrSavedConversationCorrupt, ErrCorrupt, "CHATGPT_CONVERSATION_STATE_CORRUPT"},
		{repo.ErrSavedConversationUnsafe, ErrUnsafe, "CHATGPT_CONVERSATION_STATE_UNSAFE"},
		{errors.New("disk"), ErrUnavailable, "CHATGPT_CONVERSATION_STATE_FAILED"},
	} {
		d := written(stored())
		d.failure, d.answer = row.cause, repo.SavedConversationRefused
		service := started(t, d)
		ctx := context.Background()
		_, err := service.Recover(ctx, RecoverCommand{})
		if !errors.Is(err, row.want) || err.Error() != row.code || failure.Of(err) != failure.Refused {
			t.Error(row.cause, err)
		}
		d.failure = nil
		again, err := service.Recover(ctx, RecoverCommand{})
		if err != nil || *again != (RecoverResult{Known: told("unavailable")}) || d.loads != 1 {
			t.Error(row.cause, again, err, d.loads)
		}
		kept, err := service.Retain(ctx, finished("completed", address))
		if err != nil || *kept != (RetainResult{told("unavailable")}) {
			t.Error(row.cause, kept, err)
		}
		if removed, err := service.Remove(ctx, RemoveCommand{}); removed != nil || !errors.Is(err, ErrUnavailable) {
			t.Error(row.cause, removed, err)
		}
		if d.saves != 0 || d.record == nil {
			t.Error(row.cause, "the file was touched", d.saves)
		}
	}
}
