//go:build darwin || linux

package folder

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyADirectoryIsMeasured(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	folder, file, link := filepath.Join(base, "folder"), filepath.Join(base, "file"), filepath.Join(base, "link")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
	roots := Roots{}
	identity, found := roots.Identity(folder)
	if !found || identity.Device == "" || identity.Inode == "" || !roots.Reachable(folder) {
		t.Fatal(identity, found)
	}
	for _, path := range []string{file, link, filepath.Join(base, "absent")} {
		if _, found := roots.Identity(path); found {
			t.Error("measured", path)
		}
	}
	// A folder reached through a link is measured and is not its own path.
	inner := filepath.Join(folder, "inner")
	if err := os.Mkdir(inner, 0o700); err != nil {
		t.Fatal(err)
	}
	through := filepath.Join(link, "inner")
	if _, found := roots.Identity(through); !found || roots.Reachable(through) {
		t.Fatal("a path through a link was taken as canonical")
	}
	if roots.Reachable(filepath.Join(base, "absent")) {
		t.Fatal("nothing was reachable")
	}
}
