//go:build darwin || linux

package lifecycle

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/lifecycle"
)

func TestPrepareOutcomes(t *testing.T) {
	s, repo, _ := fixture(t)
	if err := prepare(s, "x"); !errors.Is(err, domain.ErrDigest) {
		t.Fatal(err)
	}
	repo.sync = errDisk
	if err := prepare(s, a); !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	repo.sync, repo.release = nil, errDisk
	if err := prepare(s, b); !errors.Is(err, errDisk) || failure.Of(err) != failure.Unknown {
		t.Fatal(err)
	}
	// Nothing to revoke and nothing written: a plain refusal.
	s, _, root := fixture(t)
	shells := filepath.Join(root, "execution-fence")
	if err := errors.Join(os.Mkdir(shells, 0o700), os.WriteFile(filepath.Join(shells, "shell-x"), nil, 0o600)); err != nil {
		t.Fatal(err)
	}
	if err := prepare(s, a); !errors.Is(err, domain.ErrShell) || failure.Of(err) != failure.Refused {
		t.Fatal(err)
	}
}
