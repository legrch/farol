//go:build linux && farol_linux_desk

package trace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheMachineIsTheFolderThatSaysSo(t *testing.T) {
	machine := t.TempDir()
	if err := os.WriteFile(filepath.Join(machine, "desk.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if found := above(filepath.Join(machine, "a", "b")); found != machine {
		t.Fatalf("found %q", found)
	}
}
