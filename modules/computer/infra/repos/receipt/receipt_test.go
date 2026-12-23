//go:build darwin || linux

package receipt

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	domain "github.com/legrch/farol/modules/computer/domain/receipt"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

func fixture(t *testing.T) (*Repo, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(root, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	repo, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	return repo, filepath.Join(root, domain.Name)
}

func TestNewTakesAnAbsoluteRoot(t *testing.T) {
	for _, root := range []string{"", "relative", "/a\x00b"} {
		if _, err := New(root); !errors.Is(err, domain.ErrRoot) {
			t.Errorf("%q: %v", root, err)
		}
	}
}

func TestReadCreatesAndRepairsNothing(t *testing.T) {
	repo, path := fixture(t)
	absent, err := New(filepath.Join(repo.root, "absent"))
	if err != nil {
		t.Fatal(err)
	}
	if value, err := absent.Read(); value != nil || err != nil {
		t.Fatal(value, err)
	}
	if _, err := os.Lstat(absent.root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("made the root")
	}
	if err := os.Chmod(repo.root, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Read(); !errors.Is(err, domain.ErrUnsafe) {
		t.Fatal(err)
	}
	// A cleanup narrows its own root.
	if err := repo.Clear(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(repo.root); err != nil || info.Mode().Perm() != 0o700 {
		t.Fatal(info.Mode(), err)
	}
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if value, err := repo.Read(); value != nil || !errors.Is(err, domain.ErrUnsafe) {
		t.Fatal("a pipe", value, err)
	}
}

func TestARemovalThatIsNotDurableIsUnknown(t *testing.T) {
	repo, path := fixture(t)
	if err := os.WriteFile(path, []byte("half"), 0o600); err != nil {
		t.Fatal(err)
	}
	if value, err := repo.Read(); value != nil || !errors.Is(err, domain.ErrInvalid) {
		t.Fatal(value, err)
	}
	refused := errors.New("sync refused")
	repo.sync = func(int) error { return refused }
	if err := repo.Clear(); !errors.Is(err, refused) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestAHeldRootNoticesThatItsNameMoved(t *testing.T) {
	repo, _ := fixture(t)
	held, err := repo.Hold()
	if err != nil {
		t.Fatal(err)
	}
	if device, inode := held.Identity(); device == "" || inode == "" || !held.Same() {
		t.Fatal(device, inode)
	}
	if err := held.Sync(); err != nil {
		t.Fatal(err)
	}
	moved := repo.root + ".moved"
	if err := errors.Join(os.Rename(repo.root, moved), os.Mkdir(repo.root, 0o700)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(moved) })
	if held.Same() {
		t.Fatal("another directory passed for the held one")
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
}

// A receipt that was removed is unknown whatever fails after it, the closing of
// the root included.
func TestARemovalWhoseRootCannotBeClosedIsUnknown(t *testing.T) {
	repo, path := fixture(t)
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	failed := errors.New("close")
	repo.close = func(fd int) error { return errors.Join(unix.Close(fd), failed) }
	if err := repo.Clear(); !errors.Is(err, failed) || failure.Of(domain.Refused(err)) != failure.Unknown {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the receipt is still there", err)
	}
}
