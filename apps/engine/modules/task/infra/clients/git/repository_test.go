//go:build darwin || linux

package git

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
	want, err := Client{}.Measure(own)
	if err != nil {
		t.Fatal(err)
	}
	want.GitCommonDirectory = filepath.Join(own, ".git")
	if got, err := (Client{}).Repository(ctx, own); err != nil || got != want {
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
	for link, target := range map[string]string{
		filepath.Join(base, "alias"):          own,
		filepath.Join(base, "up"):             base,
		filepath.Join(base, "linked", ".git"): filepath.Join(source, ".git"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	for name, path := range map[string]string{
		"a link":             filepath.Join(base, "alias"),
		"a link in the path": filepath.Join(base, "up", "own"),
		"a trailing slash":   own + "/",
		"a way back":         own + "/../own",
		"a relative path":    "own",
		"no path":            "",
		"a linked worktree":  filepath.Join(base, "worktree"),
		"a submodule":        filepath.Join(own, "module"),
		"a bare repository":  filepath.Join(base, "bare"),
		"an unborn HEAD":     filepath.Join(base, "unborn"),
		"a linked .git":      filepath.Join(base, "linked"),
		"no repository":      filepath.Join(base, "plain"),
		"below one":          filepath.Join(own, ".git", "refs"),
	} {
		if got, err := (Client{}).Repository(ctx, path); !errors.Is(err, domain.ErrAgentProject) || got != (task.Root{}) {
			t.Error(name, got, err)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := (Client{}).Repository(cancelled, own); !errors.Is(err, context.Canceled) {
		t.Error("cancelled: ", err)
	}
}

func TestFoldersRefuseARepositorySwappedBetweenTheMeasurements(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, swapped := range map[string]string{
		"the folder": "",
		"its .git":   ".git",
	} {
		own := repository(t, base, "own"+swapped)
		asked := 0
		counting := swapping{context.Background(), &asked, func() {}}
		if _, err := (Client{}).Repository(counting, own); err != nil {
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
		if got, err := (Client{}).Repository(replace, own); !errors.Is(err, domain.ErrAgentProject) || left > 0 {
			t.Error(name, got, err, left)
		}
	}
}
