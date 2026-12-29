//go:build darwin || linux

package fence

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func TestOnlyTheOwnerClearsItsMarkerAndQuarantineFencesTheOwnerToo(t *testing.T) {
	s, repo, root := fixture(t)
	if err := admitted(t, s); err != nil {
		t.Fatal(err)
	}
	reserve := func() {
		if _, err := s.Reserve(ctx, ReserveCommand{OperationID: "cmd"}); err != nil {
			t.Fatal(err)
		}
	}
	reserve()
	if err := admitted(t, s); err != nil {
		t.Fatal(err)
	}
	other := New(repo, time.Now)
	if err := admitted(t, other); !errors.Is(err, domain.ErrUnread) {
		t.Fatal(err)
	}
	repo.sync = errDisk
	if _, err := s.Clear(ctx, ClearCommand{OperationID: "cmd"}); failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	// Still owned, and already gone: there is nothing to prove over.
	if _, err := s.Clear(ctx, ClearCommand{OperationID: "cmd"}); !errors.Is(err, domain.ErrOwner) {
		t.Fatal(err)
	}
	repo.sync = nil
	reserve()
	if _, err := s.Quarantine(ctx, QuarantineCommand{OperationID: "cmd"}); err != nil {
		t.Fatal(err)
	}
	if err := admitted(t, s); !errors.Is(err, domain.ErrUnread) {
		t.Fatal(err)
	}
	if _, err := s.Clear(ctx, ClearCommand{OperationID: "cmd"}); !errors.Is(err, domain.ErrOwner) {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(root, domain.Directory, domain.Shell("cmd"))); err != nil {
		t.Fatal(err)
	}
}
