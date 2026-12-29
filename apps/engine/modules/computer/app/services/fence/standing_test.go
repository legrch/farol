//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func (f *faults) Admission(ctx context.Context, exclusive bool) (repo.FenceLock, bool, error) {
	lock, busy, err := f.Repo.Admission(ctx, exclusive)
	if lock != nil && f.admission != nil {
		lock = broken{lock, f.admission}
	}
	return lock, busy, err
}

// A record stands whatever it holds; a lock and an empty directory do not. What
// cannot be listed is not answered.
func TestOnlyARecordStands(t *testing.T) {
	s, _, root := fixture(t)
	standing := func() bool {
		t.Helper()
		result, err := s.Standing(ctx, StandingQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return result.Recorded
	}
	if standing() {
		t.Fatal("a root without a fence")
	}
	if err := raise(s, "1", "t"); err != nil {
		t.Fatal(err)
	}
	if !standing() {
		t.Fatal("a raised record")
	}
	if err := os.WriteFile(filepath.Join(root, domain.Directory, domain.Name("1")), []byte("torn"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !standing() {
		t.Fatal("a record that cannot be read")
	}
	if _, err := s.Lower(ctx, LowerCommand{OperationID: "1"}); err != nil {
		t.Fatal(err)
	}
	if standing() {
		t.Fatal("the lock the raise left")
	}
	if err := os.Remove(filepath.Join(root, domain.Directory, domain.Admission)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, domain.Directory)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, domain.Directory), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Standing(ctx, StandingQuery{}); !errors.Is(err, domain.ErrUnread) {
		t.Fatal(err)
	}
}
