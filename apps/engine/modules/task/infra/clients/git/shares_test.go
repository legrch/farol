//go:build darwin || linux

package git

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestFoldersShareOneGitCommonDirectory(t *testing.T) {
	ctx := context.Background()
	f, other := newFixture(t, true), newFixture(t, false)
	if err := (Client{}).Shares(ctx, f.root); err != nil {
		t.Fatal(err)
	}
	// The project folder of the linked one shares the same directory.
	project, err := Client{}.Measure(filepath.Dir(f.common))
	if err != nil {
		t.Fatal(err)
	}
	project.GitCommonDirectory = f.common
	if err := (Client{}).Shares(ctx, project); err != nil {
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
		if change(&root); (Client{}).Shares(ctx, root) == nil {
			t.Error(name)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if (Client{}).Shares(cancelled, f.root) == nil {
		t.Error("cancelled")
	}
}
