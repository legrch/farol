//go:build unix

package filesystem

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// scratch is a canonical private directory with one executable file in it.
func scratch(t *testing.T) (string, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "codex")
	if err := os.WriteFile(file, []byte("bytes"), 0o700); err != nil {
		t.Fatal(err)
	}
	return root, file
}

func TestEntryDoesNotFollowTheName(t *testing.T) {
	root, file := scratch(t)
	link := filepath.Join(root, "link")
	if err := os.Symlink(filepath.Join(root, "missing"), link); err != nil {
		t.Fatal(err)
	}
	var files Executables
	for name, want := range map[string]codex.Entry{
		file: codex.Named, link: codex.Named, root: codex.Other,
		filepath.Join(root, "missing"): codex.Absent, filepath.Join(file, "under"): codex.Absent,
	} {
		if got := files.Entry(name); got != want {
			t.Error(name, got)
		}
	}
}

func TestResolveFollowsLinksAndNamesWhyItCannot(t *testing.T) {
	root, file := scratch(t)
	good, dangling, loop := filepath.Join(root, "good"), filepath.Join(root, "dangling"), filepath.Join(root, "loop")
	for link, target := range map[string]string{good: file, dangling: filepath.Join(root, "missing"), loop: loop} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	var files Executables
	if got, refusal := files.Resolve(good); got != file || refusal != "" {
		t.Fatal(got, refusal)
	}
	if got, refusal := files.Resolve(dangling); got != "" || refusal != codex.Unreadable {
		t.Fatal(got, refusal)
	}
	if got, refusal := files.Resolve(loop); got != "" || refusal != codex.SymlinkLoop {
		t.Fatal(got, refusal)
	}
}

func TestVersionsListsOneDirectory(t *testing.T) {
	root, file := scratch(t)
	var files Executables
	if got := files.Versions(root); !slices.Equal(got, []string{"codex"}) {
		t.Fatal(got)
	}
	if files.Versions(file) != nil || files.Versions(filepath.Join(root, "missing")) != nil {
		t.Fatal("unlisted directory answered names")
	}
}
