//go:build darwin || linux

package codex

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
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

// repositoryGit runs real Git in a disposable folder, with no settings of the
// account.
func repositoryGit(t *testing.T, directory string, arguments ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory, "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid",
		"-c", "protocol.file.allow=always", "-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, arguments...)...)
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + directory, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null"}
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatal(arguments, err, string(out))
	}
}

func repository(t *testing.T, base, name string) string {
	t.Helper()
	path := filepath.Join(base, name)
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	repositoryGit(t, path, "init", "-q")
	repositoryGit(t, path, "commit", "-q", "--allow-empty", "-m", "first")
	return path
}

// swapping changes the folder when the context is asked for the last time that
// a good reading asks.
type swapping struct {
	context.Context
	left *int
	swap func()
}

func (c swapping) Err() error {
	if *c.left--; *c.left == 0 {
		c.swap()
	}
	return nil
}

func TestFoldersProveARepositoryOfItsOwn(t *testing.T) {
	ctx := context.Background()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	own := repository(t, base, "own")
	want, err := Folders{}.Measure(own)
	if err != nil {
		t.Fatal(err)
	}
	want.GitCommonDirectory = filepath.Join(own, ".git")
	if got, err := (Folders{}).Repository(ctx, own); err != nil || got != want {
		t.Fatal(got, err)
	}
	source := repository(t, base, "source")
	repositoryGit(t, own, "worktree", "add", "-q", filepath.Join(base, "worktree"))
	repositoryGit(t, own, "submodule", "--quiet", "add", source, "module")
	repositoryGit(t, base, "init", "-q", "--bare", filepath.Join(base, "bare"))
	repositoryGit(t, base, "init", "-q", filepath.Join(base, "unborn"))
	for _, name := range []string{"linked", "plain"} {
		if err := os.Mkdir(filepath.Join(base, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{filepath.Join(base, "alias"): own, filepath.Join(base, "up"): base, filepath.Join(base, "linked", ".git"): filepath.Join(source, ".git")} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	for name, path := range map[string]string{
		"a link": filepath.Join(base, "alias"), "a link in the path": filepath.Join(base, "up", "own"),
		"a trailing slash": own + "/", "a way back": own + "/../own", "a relative path": "own", "no path": "",
		"a linked worktree": filepath.Join(base, "worktree"), "a submodule": filepath.Join(own, "module"),
		"a bare repository": filepath.Join(base, "bare"), "an unborn HEAD": filepath.Join(base, "unborn"),
		"a linked .git": filepath.Join(base, "linked"), "no repository": filepath.Join(base, "plain"), "below one": filepath.Join(own, ".git", "refs"),
	} {
		if got, err := (Folders{}).Repository(ctx, path); !errors.Is(err, domain.ErrAgentProject) || got != (task.Root{}) {
			t.Error(name, got, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := (Folders{}).Repository(cancelled, own); !errors.Is(err, context.Canceled) {
		t.Error("cancelled: ", err)
	}
}

func TestFoldersRefuseARepositorySwappedBetweenTheMeasurements(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, swapped := range map[string]string{"the folder": "", "its .git": ".git"} {
		own := repository(t, base, "own"+swapped)
		asked := 0
		counting := swapping{context.Background(), &asked, func() {}}
		if _, err := (Folders{}).Repository(counting, own); err != nil {
			t.Fatal(name, err)
		}
		left := -asked
		replace := swapping{context.Background(), &left, func() {
			path := filepath.Join(own, swapped)
			if err := os.Rename(path, path+"-moved"); err != nil {
				t.Fatal(err)
			}
			if swapped == "" {
				repository(t, base, "own")
			} else if err := os.Mkdir(path, 0o700); err != nil {
				t.Fatal(err)
			}
		}}
		if got, err := (Folders{}).Repository(replace, own); !errors.Is(err, domain.ErrAgentProject) || left > 0 {
			t.Error(name, got, err, left)
		}
	}
}
