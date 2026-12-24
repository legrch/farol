//go:build darwin || linux

package fence

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/fence"
)

func TestTheBorrowedHistoryIsTheArchive(t *testing.T) {
	s, _, root := fixture(t)
	if interrupted, err := Borrow(s).Preserve(ctx); interrupted || err != nil {
		t.Fatal(interrupted, err)
	}
	directory := filepath.Join(root, domain.Directory)
	if err := errors.Join(os.Mkdir(directory, 0o700), os.WriteFile(filepath.Join(directory, domain.Shell("c")), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if interrupted, err := Borrow(s).Preserve(ctx); !interrupted || err != nil {
		t.Fatal(interrupted, err)
	}
	if err := os.WriteFile(filepath.Join(directory, "shell-old"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if interrupted, err := Borrow(s).Preserve(ctx); interrupted || !errors.Is(err, domain.ErrShell) {
		t.Fatal(interrupted, err)
	}
}
