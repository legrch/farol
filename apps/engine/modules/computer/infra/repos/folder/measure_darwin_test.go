package folder

import (
	"os"
	"path/filepath"
	"testing"
)

// macOS only: its volumes may ignore the case of a name, and the saved root has
// to be spelled as the disk spells it.
func TestAnotherSpellingIsNotCanonical(t *testing.T) {
	base, err := canonical(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(base, "Folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base, "folder")
	if _, err := (Roots{}).IdentifyRoot(other); err != nil {
		t.Skip("this volume keeps the case of names apart")
	}
	spelled, err := canonical(other)
	if err != nil || spelled != filepath.Join(base, "Folder") || (Roots{}).CheckRoot(other) == nil {
		t.Fatal(spelled, err)
	}
}
