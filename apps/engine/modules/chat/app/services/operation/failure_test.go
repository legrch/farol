package operation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestAFailureSaysWhatMayBeStored(t *testing.T) {
	for _, refused := range []error{ErrUnavailable, errUnsafe, errCorrupt, errExcluded} {
		if failure.Of(refused) != failure.Refused {
			t.Error(refused)
		}
	}
	if failure.Of(errUnconfirmed) != failure.Unknown {
		t.Fatal("an unconfirmed change reads as refused")
	}
	// The adapters answer these words.
	for refused, code := range map[error]string{
		errExcluded: "CHATGPT_TASK_PROMOTION_PENDING", errUnconfirmed: "CHATGPT_TASK_JOURNAL_FAILED",
	} {
		if refused.Error() != code {
			t.Error(refused, code)
		}
	}
	for cause, want := range map[error]error{
		repo.ErrOperationUnsafe: errUnsafe, repo.ErrOperationCorrupt: errCorrupt,
		repo.ErrOperationUnreadable: ErrUnavailable, errors.New("x"): ErrUnavailable,
	} {
		if got := unread(cause); got != want {
			t.Error(cause, got)
		}
	}
	if unsaved(errors.Join(repo.ErrOperationUnsaved, client.ErrLeaseLost)) != errExcluded || unsaved(repo.ErrOperationUnsaved) != ErrUnavailable {
		t.Fatal("unsaved")
	}
}
