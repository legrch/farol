//go:build darwin || linux

package codex

// Synthetic filesystem metadata only: no Git command, child, provider, native
// selection or installed profile. These tests qualify only the metadata reader.

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"golang.org/x/sys/unix"
)

type gitMetadataFixture struct {
	root               task.Root
	common, admin, dot string
}

func gitMetadataWrite(t *testing.T, name, value string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}

func newGitMetadataFixture(t *testing.T, linked bool) gitMetadataFixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	common := filepath.Join(base, "project", ".git")
	root := filepath.Dir(common)
	for _, p := range []string{filepath.Join(common, "objects"), filepath.Join(common, "refs")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	gitMetadataWrite(t, filepath.Join(common, "HEAD"), "ref: refs/heads/unborn\n")
	f := gitMetadataFixture{common: common, admin: common, dot: common}
	if linked {
		root = filepath.Join(base, "writer")
		f.admin = filepath.Join(common, "worktrees", "writer")
		if err := os.MkdirAll(f.admin, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(root, 0700); err != nil {
			t.Fatal(err)
		}
		f.dot = filepath.Join(root, ".git")
		gitMetadataWrite(t, f.dot, "gitdir: ../project/.git/worktrees/writer\n")
		gitMetadataWrite(t, filepath.Join(f.admin, "commondir"), "../..\n")
		gitMetadataWrite(t, filepath.Join(f.admin, "gitdir"), f.dot+"\n")
		gitMetadataWrite(t, filepath.Join(f.admin, "HEAD"), "ref: refs/heads/unborn\n")
	}
	var stat unix.Stat_t
	if err := unix.Lstat(root, &stat); err != nil {
		t.Fatal(err)
	}
	f.root = task.Root{Path: root, Device: strconv.FormatUint(uint64(stat.Dev), 10), Inode: strconv.FormatUint(uint64(stat.Ino), 10), GitCommonDirectory: common}
	return f
}
