//go:build darwin || linux

package fence

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func (f *faults) LockAdmission(ctx context.Context, exclusive bool) (*repoport.LockAdmissionResult, error) {
	admission, err := f.Repo.LockAdmission(ctx, exclusive)
	if admission != nil && admission.Lock != nil && f.admission != nil {
		admission.Lock = broken{admission.Lock, f.admission}
	}
	return admission, err
}

// A record stands whatever it holds; a lock and an empty directory do not. What
// cannot be listed is not answered.
func TestOnlyARecordStands(t *testing.T) {
	s, _, root := fixture(t)
	standing := func() bool {
		t.Helper()
		recorded, err := s.Standing(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return recorded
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
	if err := os.WriteFile(filepath.Join(root, fence.Directory, fence.Name("1")), []byte("torn"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !standing() {
		t.Fatal("a record that cannot be read")
	}
	if err := s.Lower(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	if standing() {
		t.Fatal("the lock the raise left")
	}
	if err := os.Remove(filepath.Join(root, fence.Directory, fence.Admission)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, fence.Directory)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, fence.Directory), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Standing(ctx); !errors.Is(err, domain.ErrFenceUnread) {
		t.Fatal(err)
	}
}
