package disk

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/tests/support/closeprobe"
)

// A store is never made over what only a served profile leaves without one.
func TestCreateRefusesOverWhatOnlyAServedProfileLeaves(t *testing.T) {
	left := map[string]string{LockName: journalMarker}
	for _, name := range []string{
		transitionName, stopLedgerName, stopWitnessName,
		"computer-connection-check.json", "computer-connection-check.present",
		"computer-connection-check-history.json", "computer-connection-check-history.present",
	} {
		left[name] = "{}"
	}
	for name, content := range left {
		t.Run(name, func(t *testing.T) {
			root := closeprobe.PrivateRoot(t)
			if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			d, err := Open(context.Background(), root, Native())
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if err := d.Create([]byte("{}\n")); err == nil {
				t.Fatal("created over it")
			}
			if _, err := os.Lstat(filepath.Join(root, stateName)); !os.IsNotExist(err) {
				t.Fatal("a store was made", err)
			}
		})
	}
}
