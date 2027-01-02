//go:build darwin || linux

package disk

import (
	"os"
	"path/filepath"
	"testing"
)

func TestObservationRefusesANonemptyWriterLock(t *testing.T) {
	o, root, _ := streamFixture(t, 1)
	if err := o.check(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root.Path, writerName), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	code(t, o.check(), "COMPUTER_MUTATION_STORE_UNAVAILABLE")
}
