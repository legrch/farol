//go:build darwin || linux

package git

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestFoldersMeasureOnlyPhysicalDirectories(t *testing.T) {
	f := newFixture(t, true)
	got, err := Client{}.Measure(f.root.Path)
	if err != nil || got != (task.Root{
		Path:   f.root.Path,
		Device: f.root.Device,
		Inode:  f.root.Inode,
	}) {
		t.Fatal(got, err)
	}
	parent := filepath.Dir(f.root.Path)
	link := filepath.Join(parent, "link")
	if err := os.Symlink(f.root.Path, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(parent, filepath.Join(parent, "up")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{link, filepath.Join(parent, "up", "writer"), f.dot, filepath.Join(parent, "nothing"), "writer", f.root.Path + "/", ""} {
		if _, err := (Client{}).Measure(path); err == nil {
			t.Error("measured ", path)
		}
	}
}
