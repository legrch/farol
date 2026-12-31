//go:build darwin || linux

package codex

// Repositories here are made by the Git of the host running the test, and read
// back without it.
import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"golang.org/x/sys/unix"
)

// gitAttempt runs Git on a repository of the test, under no configuration but
// the one given here.
func gitAttempt(directory string, args ...string) (string, error) {
	command := exec.Command("git", args...)
	command.Dir = directory
	command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + directory, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@invalid", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@invalid"}
	out, err := command.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		err = fmt.Errorf("%w: %s", err, exit.Stderr)
	}
	return strings.TrimSpace(string(out)), err
}

func gitRun(t *testing.T, directory string, args ...string) string {
	t.Helper()
	out, err := gitAttempt(directory, args...)
	if err != nil {
		t.Fatal(args, err)
	}
	return out
}

// gitRepository is a repository with one commit on main.
func gitRepository(t *testing.T, format ...string) string {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	gitRun(t, base, append(append([]string{"init", "-q", "-b", "main"}, format...), "project")...)
	project := filepath.Join(base, "project")
	gitRun(t, project, "commit", "-q", "--allow-empty", "-m", "one")
	return project
}

// gitLinked adds a worktree of project on its own branch, one commit ahead.
func gitLinked(t *testing.T, project string) string {
	t.Helper()
	gitRun(t, project, "worktree", "add", "-q", "-b", "side", "../side")
	side := filepath.Join(filepath.Dir(project), "side")
	gitRun(t, side, "commit", "-q", "--allow-empty", "-m", "two")
	return side
}

// gitChain points HEAD at main through that many further symbolic refs.
func gitChain(t *testing.T, project string, links int) {
	t.Helper()
	previous := "refs/heads/main"
	for n := range links {
		name := "refs/heads/link" + strconv.Itoa(n)
		gitRun(t, project, "symbolic-ref", name, previous)
		previous = name
	}
	gitRun(t, project, "symbolic-ref", "HEAD", previous)
}

func gitRoot(t *testing.T, worktree, project string) task.Root {
	t.Helper()
	var s unix.Stat_t
	if err := unix.Lstat(worktree, &s); err != nil {
		t.Fatal(err)
	}
	return task.Root{Path: worktree, Device: strconv.FormatUint(uint64(s.Dev), 10), Inode: strconv.FormatUint(uint64(s.Ino), 10),
		GitCommonDirectory: filepath.Join(project, ".git")}
}

func TestRevisionsReadWhatGitReads(t *testing.T) {
	// Each case prepares a repository and names the worktree that is asked about.
	cases := map[string]func(t *testing.T, project string) string{
		"a branch": func(_ *testing.T, project string) string { return project },
		"detached": func(t *testing.T, project string) string {
			gitRun(t, project, "checkout", "-q", "--detach")
			return project
		},
		"packed": func(t *testing.T, project string) string {
			gitRun(t, project, "tag", "-a", "-m", "tag", "v1")
			gitRun(t, project, "pack-refs", "--all")
			return project
		},
		"an emptied directory over a packed ref": func(t *testing.T, project string) string {
			gitRun(t, project, "pack-refs", "--all")
			if err := os.Mkdir(filepath.Join(project, ".git", "refs", "heads", "main"), 0700); err != nil {
				t.Fatal(err)
			}
			return project
		},
		"the longest chain of symbolic refs Git takes": func(t *testing.T, project string) string {
			gitChain(t, project, gitSymbolicRefs-1) // HEAD is one of them.
			return project
		},
		"a nested branch name": func(t *testing.T, project string) string {
			gitRun(t, project, "checkout", "-q", "-b", "feature/one.two_three-4")
			return project
		},
		"a linked worktree": gitLinked,
		"a linked worktree, packed": func(t *testing.T, project string) string {
			side := gitLinked(t, project)
			gitRun(t, project, "pack-refs", "--all")
			return side
		},
		"a linked worktree, detached": func(t *testing.T, project string) string {
			side := gitLinked(t, project)
			gitRun(t, side, "checkout", "-q", "--detach")
			return side
		},
		"a worktree's own ref": func(t *testing.T, project string) string {
			side := gitLinked(t, project)
			gitRun(t, side, "update-ref", "refs/worktree/pin", "HEAD")
			gitRun(t, side, "symbolic-ref", "HEAD", "refs/worktree/pin")
			return side
		},
	}
	for format, init := range map[string][]string{"sha1": nil, "sha256": {"--object-format=sha256"}} {
		for name, prepare := range cases {
			t.Run(format+" "+name, func(t *testing.T) {
				project := gitRepository(t, init...)
				worktree := prepare(t, project)
				want := gitRun(t, worktree, "rev-parse", "HEAD")
				got, err := Revisions{}.Head(context.Background(), gitRoot(t, worktree, project))
				if err != nil || got != want || len(got) != map[string]int{"sha1": 40, "sha256": 64}[format] {
					t.Fatal("read another commit than Git", got, want, err)
				}
			})
		}
	}
}

func TestRevisionsAreUnavailableRatherThanGuessed(t *testing.T) {
	ref := func(project string, name ...string) string {
		return filepath.Join(append([]string{project, ".git"}, name...)...)
	}
	// packedOnly leaves main in packed-refs alone and returns what that holds.
	packedOnly := func(t *testing.T, project string) string {
		gitRun(t, project, "pack-refs", "--all")
		data, err := os.ReadFile(ref(project, "packed-refs"))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	cases := map[string]func(t *testing.T, project string){
		"no such branch": func(t *testing.T, project string) {
			gitRun(t, project, "symbolic-ref", "HEAD", "refs/heads/none")
		},
		"no such branch beside a packed one": func(t *testing.T, project string) {
			packedOnly(t, project)
			gitRun(t, project, "symbolic-ref", "HEAD", "refs/heads/none")
		},
		"a name the reader does not follow": func(t *testing.T, project string) {
			gitRun(t, project, "checkout", "-q", "-b", "plus+sign")
		},
		"the first chain Git refuses": func(t *testing.T, project string) {
			gitChain(t, project, gitSymbolicRefs)
			if got, err := gitAttempt(project, "rev-parse", "--verify", "HEAD"); err == nil {
				t.Fatal("Git takes this chain", got)
			}
		},
		"a cycle": func(t *testing.T, project string) {
			gitRun(t, project, "symbolic-ref", "refs/heads/a", "refs/heads/b")
			gitRun(t, project, "symbolic-ref", "refs/heads/b", "refs/heads/a")
			gitRun(t, project, "symbolic-ref", "HEAD", "refs/heads/a")
		},
		// The packed entry is older than the file that shadows it.
		"an odd ref over a packed one": func(t *testing.T, project string) {
			packedOnly(t, project)
			gitMetadataWrite(t, ref(project, "refs", "heads", "main"), "not a commit\n")
		},
		"a short object name": func(t *testing.T, project string) {
			gitMetadataWrite(t, ref(project, "refs", "heads", "main"), strings.Repeat("a", 39)+"\n")
		},
		"a ref that is a link": func(t *testing.T, project string) {
			main := ref(project, "refs", "heads", "main")
			if err := errors.Join(os.Rename(main, main+"-kept"), os.Symlink("main-kept", main)); err != nil {
				t.Fatal(err)
			}
		},
		"a directory at the name and nothing packed": func(t *testing.T, project string) {
			main := ref(project, "refs", "heads", "main")
			if err := errors.Join(os.Remove(main), os.Mkdir(main, 0700)); err != nil {
				t.Fatal(err)
			}
		},
		"an odd packed line": func(t *testing.T, project string) {
			gitMetadataWrite(t, ref(project, "packed-refs"), packedOnly(t, project)+"nonsense\n")
		},
		"packed refs cut short": func(t *testing.T, project string) {
			gitMetadataWrite(t, ref(project, "packed-refs"), strings.TrimSuffix(packedOnly(t, project), "\n"))
		},
		"a name packed twice": func(t *testing.T, project string) {
			gitMetadataWrite(t, ref(project, "packed-refs"), packedOnly(t, project)+strings.Repeat("a", 40)+" refs/heads/main\n")
		},
		"packed refs beyond the bound": func(t *testing.T, project string) {
			other := strings.Repeat("a", 40) + " refs/heads/other\n"
			gitMetadataWrite(t, ref(project, "packed-refs"), packedOnly(t, project)+strings.Repeat(other, gitPackedBytes/len(other)+1))
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			project := gitRepository(t)
			prepare(t, project)
			got, err := Revisions{}.Head(context.Background(), gitRoot(t, project, project))
			if got != "" || !errors.Is(err, domain.ErrUnavailable) {
				t.Fatal("answered", got, err)
			}
		})
	}
	project := gitRepository(t)
	moved := gitRoot(t, project, project)
	moved.Inode += "1"
	if got, err := (Revisions{}).Head(context.Background(), moved); got != "" || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("another directory", got, err)
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, stop := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer stop()
	for want, ctx := range map[error]context.Context{context.Canceled: cancelled, context.DeadlineExceeded: expired} {
		got, err := Revisions{}.Head(ctx, gitRoot(t, project, project))
		if got != "" || !errors.Is(err, domain.ErrUnavailable) || !errors.Is(err, want) {
			t.Fatal("an ended context was not told", got, err)
		}
	}
}

func TestRevisionsTellAReftableRepositoryApart(t *testing.T) {
	refused := func(t *testing.T, project string) {
		t.Helper()
		got, err := Revisions{}.Head(context.Background(), gitRoot(t, project, project))
		if got != "" || !errors.Is(err, errReftable) || !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal("not told apart", got, err)
		}
	}
	// Ref files that look whole beside the tables say nothing.
	project := gitRepository(t)
	if err := os.Mkdir(filepath.Join(project, ".git", "reftable"), 0700); err != nil {
		t.Fatal(err)
	}
	refused(t, project)

	t.Run("made by Git", func(t *testing.T) {
		base, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := gitAttempt(base, "init", "-q", "-b", "main", "--ref-format=reftable", "project"); err != nil {
			t.Skip("this Git writes no reftable: ", err)
		}
		made := filepath.Join(base, "project")
		gitRun(t, made, "commit", "-q", "--allow-empty", "-m", "one")
		refused(t, made)
	})
}

// churningContext runs a step at every consultation.
type churningContext struct {
	context.Context
	step func()
}

func (c churningContext) Err() error {
	c.step()
	return nil
}

func TestRevisionsReadAMovedRefOnceMore(t *testing.T) {
	project := gitRepository(t)
	root := gitRoot(t, project, project)
	gitRun(t, project, "pack-refs", "--all")
	old, moved := gitRun(t, project, "rev-parse", "HEAD"), strings.Repeat("b", 40)
	loose := filepath.Join(project, ".git", "refs", "heads", "main")
	probe := &steppingContext{Context: context.Background()}
	if got, err := (Revisions{}).Head(probe, root); err != nil || got != old {
		t.Fatal(got, err)
	}
	// The branch gets a loose ref at each moment of a read in turn: before it is
	// looked for, after it was found absent, and after the answer was checked.
	answers := map[string]int{}
	for at := 1; at <= probe.calls; at++ {
		got, err := Revisions{}.Head(&steppingContext{Context: context.Background(), at: at, step: func() {
			gitMetadataWrite(t, loose, moved+"\n")
		}}, root)
		if err != nil || got != old && got != moved {
			t.Fatal("a ref that moved once was not read again", at, got, err)
		}
		answers[got]++
		if err := os.Remove(loose); err != nil {
			t.Fatal(err)
		}
	}
	if answers[moved] == 0 || answers[old] == 0 {
		t.Fatal("the steps did not cross the read", answers)
	}
	// One that never stops moving is not guessed.
	moves := 0
	got, err := Revisions{}.Head(churningContext{context.Background(), func() {
		moves++
		gitMetadataWrite(t, loose, fmt.Sprintf("%040x\n", moves))
	}}, root)
	if got != "" || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("answered for a moving ref", got, err)
	}
}
