package filesystem

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// The probe compares with the stored spelling, so a link that spells its target
// in another case must resolve to that. A case-sensitive volume has no such
// alias to open.
func TestResolveSpellsTheFileAsStored(t *testing.T) {
	root, file := scratch(t)
	other := filepath.Join(root, "CODEX")
	if _, err := os.Lstat(other); err != nil {
		t.Skip("case-sensitive volume")
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(other, link); err != nil {
		t.Fatal(err)
	}
	var files Executables
	if got, refusal := files.Resolve(link); got != file || refusal != "" {
		t.Fatal(got, refusal)
	}
}

func TestResolveRefusesWhatItCannotOpen(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root opens every file")
	}
	_, file := scratch(t)
	if err := os.Chmod(file, 0o100); err != nil {
		t.Fatal(err)
	}
	var files Executables
	if got, refusal := files.Resolve(file); got != "" || refusal != codex.Unreadable {
		t.Fatal(got, refusal)
	}
}
