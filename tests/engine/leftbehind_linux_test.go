package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// What a command leaves running is ended with it, however it was left, and its
// answer says so. A stopped command left nothing: the stop ended it all.
func TestWhatACommandLeavesRunningEndsWithItAndItsAnswerSaysSo(t *testing.T) {
	t.Parallel()
	_, _, c := shell(t)
	said := func(line string, result wire.ComputerConnectorProcessResult, stdout string, want bool) {
		t.Helper()
		if left := result.EndedLeftRunning != nil && *result.EndedLeftRunning; left != want {
			t.Errorf("%q: the answer says left running %v, want %v", line, left, want)
		}
		pids := strings.Fields(stdout)
		if len(pids) == 0 {
			t.Errorf("%q: no process to look for", line)
		}
		for _, field := range pids {
			pid, err := strconv.Atoi(field)
			must(t, err)
			if _, _, running := processState(pid); running {
				t.Errorf("%q: process %d still runs", line, pid)
			}
		}
	}
	for i, row := range []struct {
		line string
		left bool
	}{
		{"sleep 300 & echo $!", true}, // it holds the output
		{"sleep 300 >/dev/null 2>&1 & echo $!", true},
		{"nohup sleep 300 >/dev/null 2>&1 & echo $!", true},
		{"setsid sleep 300 >/dev/null 2>&1 & echo $!", true},
		{`trap "" TERM; sleep 300 & echo $!`, true},
		{"sleep 0.1 & echo $!; wait", false},
		{"echo $$", false},
	} {
		result, stdout, _ := ended(t, c, "left-"+strconv.Itoa(i), row.line)
		said(row.line, result, stdout, row.left)
	}

	const line = "sleep 300 & echo $!; sleep 300"
	start := c.ok("computer.process.start", wire.ComputerConnectorProcessStart{
		Execution:   c.opened.Execution,
		CallId:      c.callID(),
		WorkspaceId: new(c.folder),
		RelativeCwd: ".",
		Command:     line,
		Write:       new(false),
	}, "stopped")
	command := data[wire.ComputerConnectorProcessStarted](t, "ComputerConnectorProcessStarted", start)
	until(t, "the command names its child", func() bool {
		read := data[wire.ComputerConnectorProcessResult](t, "ComputerConnectorProcessResult", c.ok("computer.process.read",
			wire.ComputerConnectorProcessRead{
				Execution:    c.opened.Execution,
				CallId:       c.callID(),
				OperationId:  "stopped",
				Handle:       command.Handle,
				StdoutOffset: "0",
				StderrOffset: "0",
			}, ""))
		return read.StdoutBytes != "0"
	})
	c.ok("computer.process.cancel", wire.ComputerConnectorProcessCancel{
		Execution:   c.opened.Execution,
		CallId:      c.callID(),
		OperationId: "stopped",
		Handle:      command.Handle,
	}, "stop-it")
	result, stdout, _ := followed(t, c, "stopped", start)
	said(line, result, stdout, false)
}

// A command starts in a folder of its workspace: a path that is none is refused
// as that, on the reason the answer is worded from.
func TestACommandIsRefusedWhereItsFolderIsNone(t *testing.T) {
	t.Parallel()
	fx, _, c := shell(t)
	fx.write(t, "workspace/status.txt", before)
	for i, cwd := range []string{"nowhere", "status.txt", "status.txt/under"} {
		outcome := c.call("computer.process.start", wire.ComputerConnectorProcessStart{
			Execution:   c.opened.Execution,
			CallId:      c.callID(),
			WorkspaceId: new(c.folder),
			RelativeCwd: cwd,
			Command:     "true",
			Write:       new(false),
		}, "cwd-"+strconv.Itoa(i))
		if outcome.Status != "refused" || value(outcome.Code) != "PROCESS_NATIVE_REFUSED" || value(outcome.NativeRefusalReason) != "cwd_fence" {
			t.Errorf("%s: %s %s %s", cwd, outcome.Status, value(outcome.Code), value(outcome.NativeRefusalReason))
		}
	}
}

// A worktree whose repository lies outside the approved folders: Git says it
// cannot open it, in the words the answer is recognized by. With that folder
// approved and checked too, Git reads it, and commits where it is Read & write.
func TestGitReadsAWorktreesRepositoryOnlyFromAnApprovedFolder(t *testing.T) {
	t.Parallel()
	unopened := regexp.MustCompile(`(?m)^fatal: (?:gitfile does not point to a valid repository|not a git repository): [^']`)
	for _, row := range []struct {
		access  string
		reads   bool
		commits bool
	}{{"", false, false}, {"read", true, false}, {"write", true, true}} {
		fx := newFixture(t)
		repository := filepath.Dir(fx.write(t, "library/a.txt", "one\n"))
		home := t.TempDir()
		git := func(arguments ...string) {
			t.Helper()
			command := exec.Command("git", append([]string{"-C", repository, "-c", "user.name=t", "-c", "user.email=t@t.invalid"}, arguments...)...)
			command.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "GIT_CONFIG_NOSYSTEM=1"}
			if raw, err := command.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", arguments, err, raw)
			}
		}
		git("init", "-q")
		git("add", "a.txt")
		git("commit", "-qm", "one")
		git("worktree", "add", "-q", filepath.Join(fx.workspace, "tree"), "-b", "tree")

		e := fx.start(t)
		e.approve(fx.workspace, "write")
		workspace := e.fx.folder
		allowCommands(e)
		if row.access != "" {
			device, inode := identity(t, repository)
			root, label, access := repository, "Library", row.access
			added := value(e.authority("approve-repository", wire.ComputerAuthorityChange{Command: `{"kind":"computer.add-workspace","access":"` + access + `"}`,
				Add: &wire.ComputerAuthorityAdd{
					Access: &access,
					Picked: &wire.FolderPicked{
						Answer: "chosen",
						Root:   &root,
						Label:  &label,
						Identity: &wire.FolderRootIdentity{
							Device: strconv.FormatUint(device, 10),
							Inode:  strconv.FormatUint(inode, 10),
						},
					},
				}}).WorkspaceId)
			for _, id := range []string{workspace, added} {
				e.authority("check-"+id, wire.ComputerAuthorityChange{Command: `{"kind":"computer.verify-workspace","workspaceId":"` + id + `"}`,
					Verify: &wire.ComputerAuthorityVerify{WorkspaceId: id}})
			}
		}
		e.fx.folder = workspace
		c := e.connect()
		c.discover()
		for i, line := range []string{
			"cd tree && git status --short && git log --oneline",
			"cd tree && git -c user.name=a -c user.email=a@a.invalid commit --allow-empty -qm two",
			// The command names the repository: no .git file sent Git there.
			"git --git-dir=nowhere status",
		} {
			operation := "git-" + strconv.Itoa(i)
			result, _, stderr := followed(t, c, operation, c.ok("computer.process.start", wire.ComputerConnectorProcessStart{
				Execution:   c.opened.Execution,
				CallId:      c.callID(),
				WorkspaceId: new(c.folder),
				RelativeCwd: ".",
				Command:     line,
				Write:       new(i == 1),
			}, operation))
			done := result.ExitCode != nil && *result.ExitCode == 0
			if want := []bool{row.reads, row.commits, false}[i]; done != want || unopened.MatchString(stderr) != (i < 2 && !row.reads) {
				t.Errorf("repository %q, %q: done %v, want %v: %s", row.access, line, done, want, stderr)
			}
		}
	}
}

// shell is a connector of a folder in which commands are allowed.
func shell(t *testing.T) (*fixture, *engine, *connector) {
	t.Helper()
	fx := newFixture(t)
	e := fx.start(t)
	e.approve(fx.workspace, "write")
	allowCommands(e)
	c := e.connect()
	c.discover()
	return fx, e, c
}
