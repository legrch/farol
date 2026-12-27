//go:build darwin || linux

package codex

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestFoldersMeasureOnlyPhysicalDirectories(t *testing.T) {
	f := newGitMetadataFixture(t, true)
	got, err := Folders{}.Measure(f.root.Path)
	if err != nil || got != (task.Root{Path: f.root.Path, Device: f.root.Device, Inode: f.root.Inode}) {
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
		if _, err := (Folders{}).Measure(path); err == nil {
			t.Error("measured ", path)
		}
	}
}

func TestFoldersShareOneGitCommonDirectory(t *testing.T) {
	ctx := context.Background()
	f, other := newGitMetadataFixture(t, true), newGitMetadataFixture(t, false)
	if err := (Folders{}).Shares(ctx, f.root); err != nil {
		t.Fatal(err)
	}
	// The project folder of the linked one shares the same directory.
	project, err := Folders{}.Measure(filepath.Dir(f.common))
	if err != nil {
		t.Fatal(err)
	}
	project.GitCommonDirectory = f.common
	if err := (Folders{}).Shares(ctx, project); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*task.Root){
		"another repository": func(r *task.Root) { r.GitCommonDirectory = other.common },
		"no such directory":  func(r *task.Root) { r.GitCommonDirectory = filepath.Join(f.common, "nothing") },
		"another inode":      func(r *task.Root) { r.Inode = "1" },
		"another device":     func(r *task.Root) { r.Device = "1" },
		"no folder":          func(r *task.Root) { r.Path = filepath.Dir(r.Path) },
	} {
		root := f.root
		if change(&root); (Folders{}).Shares(ctx, root) == nil {
			t.Error(name)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if (Folders{}).Shares(cancelled, f.root) == nil {
		t.Error("cancelled")
	}
}
