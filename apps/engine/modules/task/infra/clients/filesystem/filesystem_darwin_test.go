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
	var files Client
	if resolved := files.Resolve(link); resolved.Path != file || resolved.Refusal != "" {
		t.Fatal(resolved.Path, resolved.Refusal)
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
	var files Client
	if resolved := files.Resolve(file); resolved.Path != "" || resolved.Refusal != codex.Unreadable {
		t.Fatal(resolved.Path, resolved.Refusal)
	}
}
