//go:build darwin || linux

package startup_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/tests/support/role"
)

// The mutation lock is an empty directory. A process that dies after publishing
// it leaves exactly this on disk. A normal start owns its removal.
func TestAnOrdinaryStartReclaimsAnAbandonedMutationLock(t *testing.T) {
	launch := role.Stateful(t, role.First(t))
	if err := role.Start(t, launch, role.Generation).Close(); err != nil {
		t.Fatal(err)
	}
	launch = role.Next(launch, "recovery")
	launch.PreviousHostDrainConfirmed = false
	launch.StartupMode = "fresh"
	root := filepath.Join(launch.StateDirectory, "secure-mcp-connector", "computer-authority")
	marker := filepath.Join(root, "execution-fence-mutation.lock")
	if err := os.MkdirAll(marker, 0700); err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(filepath.Dir(launch.StateDirectory), "saved", "profile", "farol-state")
	if err := os.MkdirAll(saved, 0700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(saved, "config.json")
	const contents = `{"revision":7}`
	if err := os.WriteFile(note, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if err := role.Start(t, launch, "after-interruption").Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("abandoned lock remains", err)
	}
	if got, err := os.ReadFile(note); err != nil || string(got) != contents {
		t.Fatal("saved settings changed", err)
	}
}
