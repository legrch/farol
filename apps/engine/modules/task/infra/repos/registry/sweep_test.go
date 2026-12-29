//go:build darwin || linux

package registry

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestSweepLeavesLinksAndForeignFiles(t *testing.T) {
	r, file := profile(t)
	o := own(t, r)
	dir := filepath.Join(filepath.Dir(filepath.Dir(file)), inputs)
	path := func(id string) string { return filepath.Join(dir, inputName(id)) }
	other := filepath.Join(t.TempDir(), "other")
	place(t, other, []byte("private"))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, path("link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(other, path("hard")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(path("pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path("folder"), 0o700); err != nil {
		t.Fatal(err)
	}
	place(t, path("foreign"), []byte("{}"))
	place(t, path("wrong"), []byte(`{"schema":2,"kind":"product_agent_input","input":{"taskId":"other"}}`))
	place(t, filepath.Join(dir, "notes.json"), []byte("notes"))
	before, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := o.Sweep(background, registry.Stored{Revision: 1}); err == nil {
		t.Fatal("unsafe cleanup answered as complete")
	}
	for _, f := range before {
		if _, err := os.Lstat(filepath.Join(dir, f.Name())); err != nil {
			t.Fatal(f.Name(), err)
		}
	}
	if string(content(t, other)) != "private" {
		t.Fatal("link target changed")
	}
}

func TestSweepRefusesLinkedOrSharedInputDirectory(t *testing.T) {
	r, file := profile(t)
	o := own(t, r)
	dir := filepath.Join(filepath.Dir(filepath.Dir(file)), inputs)
	other := t.TempDir()
	if err := os.Symlink(other, dir); err != nil {
		t.Fatal(err)
	}
	if err := o.Sweep(background, registry.Stored{Revision: 1}); err == nil {
		t.Fatal("followed directory link")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := o.Sweep(background, registry.Stored{Revision: 1}); err == nil {
		t.Fatal("accepted a shared directory")
	}
}
