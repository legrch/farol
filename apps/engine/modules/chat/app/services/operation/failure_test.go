package operation

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestAFailureSaysWhatMayBeStored(t *testing.T) {
	for _, refused := range []error{ErrUnavailable, ErrUnsafe, ErrCorrupt, ErrExcluded, ErrHistory, ErrRecovery} {
		if failure.Of(refused) != failure.Refused {
			t.Error(refused)
		}
	}
	if failure.Of(ErrUnconfirmed) != failure.Unknown {
		t.Fatal("an unconfirmed change reads as refused")
	}
	for cause, want := range map[error]error{
		repo.ErrOperationUnsafe: ErrUnsafe, repo.ErrOperationCorrupt: ErrCorrupt,
		repo.ErrOperationUnreadable: ErrUnavailable, errors.New("x"): ErrUnavailable,
	} {
		if got := unread(cause); got != want {
			t.Error(cause, got)
		}
	}
	if unsaved(errors.Join(repo.ErrOperationUnsaved, client.ErrLeaseLost)) != ErrExcluded || unsaved(repo.ErrOperationUnsaved) != ErrUnavailable {
		t.Fatal("unsaved")
	}
}
