package confinement

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	"github.com/legrch/farol/pkg/fence"
)

// The compiler, seal and state of the Linux route over a host and a process
// that are values. pkg/fence proves the kernel's part.
func fenceFixture(t *testing.T) (Config, processclient.Command, processclient.SeatbeltSelection, process.Invocation, func(string) (authority.RootIdentity, error)) {
	t.Helper()
	command := processclient.Command{
		WorkspaceID: "work",
		Root:        "/approved/work",
		Cwd:         "/approved/work/project",
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		},
	}
	participant := authority.Participant{
		ParticipantID:     "participant",
		Role:              authority.Agent,
		MutationOwnership: authority.TaskOwnership,
		Grant: authority.Grant{
			Identity:           authority.Identity{OwnerID: "owner"},
			ComputerID:         "computer",
			ComputerGeneration: 17,
			AuthorityID:        "authority",
			Policy: authority.Policy{
				FilePolicy:   authority.RootScopedFiles,
				Capabilities: []authority.Capability{authority.Shell},
				Commands:     authority.WorkspaceCommands,
				Workspaces: []authority.Scope{{
					WorkspaceID: "work",
					Root:        "/approved/work/project",
					Mode:        authority.Subtree,
					Access:      authority.WriteAccess,
				}},
			},
		},
	}
	approval := authority.Approval{
		OwnerID:      "owner",
		ComputerID:   "computer",
		Generation:   17,
		FilePolicy:   authority.RootScopedFiles,
		Commands:     authority.WorkspaceCommands,
		Capabilities: []authority.Capability{authority.Shell},
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID:   "work",
			Root:          command.Root,
			RootIdentity:  command.RootIdentity,
			Access:        authority.WriteAccess,
			ShellVerified: true,
		}},
	}
	s := processclient.SeatbeltSelection{
		FilePolicy: authority.RootScopedFiles,
		Snapshot: authority.Snapshot{
			Participant: &participant,
			Approval:    &approval,
		},
		RuntimeID:   "cli",
		WorkspaceID: "work",
		Home:        "/owner/home",
		ScratchIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "9",
		},
		Network: authority.NoNetwork,
		Git:     processclient.RootScopedGit,
	}
	system := fence.System{
		Engine: fence.Pin{
			Path:   "/opt/farol/farol",
			SHA256: strings.Repeat("e", 64),
		},
		Trees: []string{"/usr"},
		Tools: []fence.Pin{{
			Path:   "/usr/bin/bash",
			SHA256: strings.Repeat("a", 64),
		}, {
			Path:   "/usr/bin/git",
			SHA256: strings.Repeat("b", 64),
		}},
		Files: []fence.File{{Path: "/dev/null", Write: true}},
		Path:  []string{"/usr/local/bin", "/usr/bin"},
	}
	s.MechanismSHA256, s.Scratch = system.Engine.SHA256, "/tmp/farol-shell-1"
	s.ProtectedState = &processclient.ProtectedBundle{
		Path: "/owner/home/.farol/computer",
		Identity: authority.RootIdentity{
			Device: "1",
			Inode:  "8",
		},
	}
	s.Executables = nil
	for _, tool := range system.Tools {
		s.Executables = append(s.Executables, processclient.ExecutablePin(tool))
	}
	command.Executable, command.ExecutableSHA256 = system.Tools[0].Path, system.Tools[0].SHA256
	invocation := process.Invocation{
		RuntimeID:   "cli",
		SessionID:   "session",
		ModelID:     "model",
		AdmissionID: "authority",
		Arguments:   []string{"-c", "true"},
		Input:       []byte("in"),
	}
	identity := func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{
			Device: "1",
			Inode:  "31",
		}, nil
	}
	return Config{
		RuntimeID: "cli",
		System:    system,
		Lifetime:  context.Background(),
		Clock:     systemClock{},
	}, command, s, invocation, identity
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

func addScope(s *processclient.SeatbeltSelection, id, root string, access authority.Access) {
	s.Snapshot.Participant.Grant.Workspaces = append(s.Snapshot.Participant.Grant.Workspaces, authority.Scope{
		WorkspaceID: id,
		Root:        root,
		Mode:        authority.Subtree,
		Access:      access,
	})
	s.Snapshot.Approval.Workspaces = append(s.Snapshot.Approval.Workspaces, authority.ApprovedWorkspace{
		WorkspaceID:   id,
		Root:          root,
		Access:        access,
		ShellVerified: true,
		RootIdentity: authority.RootIdentity{
			Device: "1",
			Inode:  "29",
		},
	})
}

type completion interface {
	WaitForCompletion(context.Context) error
}

func reasonOf(err error) string {
	var native *domain.NativeFailure
	if !errors.As(err, &native) || native == nil || native.Unknown {
		return ""
	}
	return string(native.Reason)
}

func TestARefusedStartKeepsNoDirectory(t *testing.T) {
	refuse := func(context.Context, fence.Launch) (fencedProcess, error) {
		return nil, &fence.Refusal{Reason: fence.Confined}
	}
	if _, scratch, err := fencedSpawn(t, refuse); err == nil || exists(scratch) {
		t.Error("a refused start left its directory", err)
	}
	// Whatever is in it was not put there by this start.
	var kept string
	if _, scratch, err := fencedSpawn(t, func(ctx context.Context, launch fence.Launch) (fencedProcess, error) {
		kept = filepath.Join(launch.Plan.Scratch.Path, "file")
		if err := os.WriteFile(kept, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		return refuse(ctx, launch)
	}); err == nil || !exists(scratch) || !exists(kept) {
		t.Error("a directory with a file was removed", err)
	}
	if _, scratch, err := fencedSpawn(t, func(context.Context, fence.Launch) (fencedProcess, error) { return nil, fence.ErrUnknown }); err == nil || !exists(scratch) {
		t.Error("an unknown start lost its directory", err)
	}
	double := &fencedDouble{
		result: ended(),
		ended:  make(chan struct{}),
	}
	if _, scratch, err := fencedSpawn(t, func(context.Context, fence.Launch) (fencedProcess, error) { return double, fence.ErrUnknown }); err == nil {
		t.Error("a possible start", err)
	} else {
		<-double.ended
		time.Sleep(50 * time.Millisecond)
		if !exists(scratch) {
			t.Error("a possible start lost its directory")
		}
	}
	// The refusal of the preparation is one as well.
	config, command, s, invocation, identity := fenceFixture(t)
	s.Scratch = filepath.Join(t.TempDir(), "farol-shell-1")
	if err := os.Mkdir(s.Scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	s.Network = "other"
	if selected, err := prepare(context.Background(), config, command, s, invocation, identity); selected != nil || err == nil || exists(s.Scratch) {
		t.Error("a refused preparation left its directory", err)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func TestFencedStartTellsRefusalFromUnknown(t *testing.T) {
	for _, reason := range []string{fence.Admission, fence.Confined, fence.Executable, fence.Workspace, fence.Cwd, fence.Directory, fence.Filesystem, fence.Helper} {
		if child, _, err := fencedSpawn(t, func(context.Context, fence.Launch) (fencedProcess, error) {
			return nil, &fence.Refusal{Reason: reason}
		}); child != nil || reasonOf(err) != reason {
			t.Error(reason, err)
		}
	}
	unknown := func(err error) bool {
		var native *domain.NativeFailure
		return errors.As(err, &native) && native.Unknown
	}
	if child, _, err := fencedSpawn(t, func(context.Context, fence.Launch) (fencedProcess, error) { return nil, fence.ErrUnknown }); child != nil || !unknown(err) {
		t.Error("a lost start", err)
	}
	// A command that may run is stopped, not forgotten.
	double := &fencedDouble{ended: make(chan struct{})}
	if child, _, err := fencedSpawn(t, func(context.Context, fence.Launch) (fencedProcess, error) { return double, fence.ErrUnknown }); child != nil || !unknown(err) {
		t.Error("a possible start", err)
	}
	select {
	case <-double.ended:
	case <-time.After(10 * time.Second):
		t.Error("a possible start was not stopped")
	}
}

func TestFencedStartNeedsItsLeaseAndTheMeasuredTools(t *testing.T) {
	config, command, s, invocation, identity := fenceFixture(t)
	selected, err := prepare(context.Background(), config, command, s, invocation, identity)
	if err != nil {
		t.Fatal(err)
	}
	p := selected.(*prepared)
	started := false
	p.start = func(context.Context, fence.Launch) (fencedProcess, error) {
		started = true
		return nil, fence.ErrUnknown
	}
	p.tools = func(context.Context) ([]fence.Pin, error) { return config.System.Tools[:1], nil }
	now, check := config.Clock.Now(), func(context.Context) error { return nil }
	for name, test := range map[string]struct {
		request clientport.Spawn
		reason  string
	}{
		"expired": {clientport.Spawn{
			Deadline: now,
			Check:    check,
		}, fence.Admission},
		"too long": {clientport.Spawn{
			Deadline: now.Add(authority.ProcessExecutionLifetime + time.Second),
			Check:    check,
		}, fence.Admission},
		"no check": {clientport.Spawn{Deadline: now.Add(time.Second)}, fence.Admission},
		"changed tools": {clientport.Spawn{
			Deadline: now.Add(time.Second),
			Check:    check,
		}, fence.Executable},
	} {
		if child, err := p.Spawn(context.Background(), test.request); child != nil || reasonOf(err) != test.reason {
			t.Error(name, err)
		}
		// Each start is the only one, whatever it answered.
		if child, err := p.Spawn(context.Background(), clientport.Spawn{
			Deadline: now.Add(time.Second),
			Check:    check,
		}); child != nil || err == nil || reasonOf(err) != "" {
			t.Error(name, "a second attempt", err)
		}
		p.attempted = false
	}
	if started {
		t.Fatal("a refused start reached the fence")
	}
}

// TestMain also is the supervisor and the stage of the real commands below, as
// the farol binary is for the engine.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == fence.Command {
		os.Exit(fence.Run(os.Args[2:]))
	}
	os.Exit(m.Run())
}

// realFence is the whole route on a Linux host: approval, plan, kernel, child.
func realFence(t *testing.T, script, input string, write bool) (*prepared, clientport.Spawn, string) {
	t.Helper()
	if !fence.Supported {
		t.Skip("NOT RUN: this platform has no fence")
	}
	if os.Geteuid() == 0 {
		t.Skip("NOT RUN: the fence refuses root")
	}
	system, err := fence.Survey(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"work", "home", "state", "farol-shell-1"} {
		if err := os.Mkdir(filepath.Join(base, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	at := func(name string) (string, authority.RootIdentity) {
		identity, err := processclient.LiveRootIdentity(filepath.Join(base, name))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(base, name), identity
	}
	config, command, s, invocation, _ := fenceFixture(t)
	config.System = system
	s.MechanismSHA256, s.Home = system.Engine.SHA256, filepath.Join(base, "home")
	s.Scratch, s.ScratchIdentity = at("farol-shell-1")
	state, stateIdentity := at("state")
	s.ProtectedState = &processclient.ProtectedBundle{
		Path:     state,
		Identity: stateIdentity,
	}
	command.Root, command.RootIdentity = at("work")
	command.Cwd, command.Write, command.Executable, command.ExecutableSHA256 = command.Root, write, system.Tools[0].Path, system.Tools[0].SHA256
	s.Snapshot.Approval.Workspaces[0].Root, s.Snapshot.Participant.Grant.Workspaces[0].Root = command.Root, command.Root
	invocation.Arguments, invocation.Input = []string{"--noprofile", "--norc", "-c", script}, []byte(input)
	selected, err := New(context.Background(), config, command, s, invocation)
	if err != nil {
		t.Fatal(err)
	}
	return selected.(*prepared), clientport.Spawn{
		Deadline: config.Clock.Now().Add(time.Minute),
		Check:    func(context.Context) error { return nil },
	}, base
}

func finished(t *testing.T, child clientport.Child) *process.Observation {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := child.(completion).WaitForCompletion(ctx); err != nil {
		t.Fatal(err)
	}
	out, err := child.Read(ctx, process.Window{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFencedCommandRunsGitInItsWorkspace(t *testing.T) {
	selected, request, base := realFence(t, `set -e
cat > file; git init -q -b main .; git config user.name T; git config user.email t@example.invalid
printf '#!/bin/sh\necho hook >> hooked\n' > .git/hooks/pre-commit; chmod +x .git/hooks/pre-commit
git add file; git commit -q -m one; git log --format=%s; cat hooked; ls -A "$TMPDIR" "$HOME" 2>&1 | wc -l; exit 5`, "typed", true)
	child, err := selected.Spawn(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	out := finished(t, child)
	if out.ExitCode == nil || *out.ExitCode != 5 || !strings.HasPrefix(string(out.Stdout), "one\nhook\n") || out.Completed() != process.Exited || out.GroupCleanup != process.CleanupConfirmed {
		t.Fatalf("%+v %q %q", out, out.Stdout, out.Stderr)
	}
	if raw, err := os.ReadFile(filepath.Join(base, "work", "file")); err != nil || string(raw) != "typed" {
		t.Fatal(string(raw), err)
	}
	if _, err := os.Stat(filepath.Join(base, "farol-shell-1")); !os.IsNotExist(err) {
		t.Fatal("the private directory outlived its command", err)
	}
	if _, err := selected.Spawn(context.Background(), request); err == nil {
		t.Fatal("a second start")
	}
}

func TestFencedCommandIsCancelledAndBounded(t *testing.T) {
	selected, request, _ := realFence(t, "echo ready; (setsid sleep 50 &); sleep 50", "", false)
	child, err := selected.Spawn(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	for limit := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if out, err := child.Read(context.Background(), process.Window{}); err != nil || string(out.Stdout) == "ready\n" {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("no output")
		}
	}
	receipt, err := child.Cancel(context.Background())
	if err != nil || receipt.Status != process.CancelStatusRequested {
		t.Fatal(receipt, err)
	}
	if out := finished(t, child); out.ExitSignal != 15 || !out.CancelRequested || out.GroupCleanup != process.CleanupConfirmed || out.Completed() != process.Exited {
		t.Fatalf("%+v", out)
	}
	if receipt, err := child.Cancel(context.Background()); err != nil || receipt.Status != process.CancelStatusRequested {
		t.Fatal("the original answer changed", receipt, err)
	}

	selected, request, _ = realFence(t, "yes", "", false)
	if child, err = selected.Spawn(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if out := finished(t, child); !out.OutputLimitReached || out.StdoutBytes+out.StderrBytes != process.MaximumOutput || !out.CancelRequested || out.GroupCleanup != process.CleanupConfirmed {
		t.Fatalf("%v %v %+v", out.StdoutBytes, out.OutputLimitReached, out.GroupCleanup)
	}
}

type lateClock struct {
	clock.Clock
	late *atomic.Bool
}

func (c lateClock) Now() time.Time {
	if c.late.Load() {
		return c.Clock.Now().Add(time.Hour)
	}
	return c.Clock.Now()
}

// The command has ended and its leftover, which ignores TERM, is being ended.
func TestNothingStopsAFencedCommandThatHasEnded(t *testing.T) {
	for _, stop := range []string{"cancel", "deadline", "authority"} {
		selected, request, _ := realFence(t, `trap "" TERM; sleep 300 & echo $$; exit 0`, "", false)
		var late, revoked atomic.Bool
		selected.policy.config.Clock = lateClock{selected.policy.config.Clock, &late}
		request.Check = func(context.Context) error {
			if revoked.Load() {
				return errors.New("revoked")
			}
			return nil
		}
		child, err := selected.Spawn(context.Background(), request)
		if err != nil {
			t.Fatal(err)
		}
		for limit := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			out, err := child.Read(context.Background(), process.Window{})
			if err != nil {
				t.Fatal(err)
			}
			if pid := strings.TrimSpace(string(out.Stdout)); pid != "" {
				if _, err := os.Stat("/proc/" + pid); os.IsNotExist(err) {
					break // It was reaped.
				}
			}
			if time.Now().After(limit) {
				t.Fatal("the command did not end")
			}
		}
		switch stop {
		case "cancel":
			if receipt, err := child.Cancel(context.Background()); err != nil || receipt.Status != process.CancelStatusAlreadyTerminal {
				t.Fatal(receipt, err)
			}
		case "deadline":
			late.Store(true)
			revoked.Store(true)
		case "authority":
			revoked.Store(true)
		}
		out := finished(t, child)
		if out.CancelRequested || out.TimedOut || out.AuthorityLost || !out.EndedLeftRunning || out.ExitCode == nil || *out.ExitCode != 0 ||
			out.GroupCleanup != process.CleanupConfirmed || out.Completed() != process.Exited {
			t.Fatalf("%s: %+v", stop, out)
		}
	}
}

func TestFencedCommandIsRefusedWhenItsRootWasReplaced(t *testing.T) {
	selected, request, base := realFence(t, "touch ran", "", true)
	work := filepath.Join(base, "work")
	if err := errors.Join(os.Rename(work, work+"-old"), os.Mkdir(work, 0o700)); err != nil {
		t.Fatal(err)
	}
	if child, err := selected.Spawn(context.Background(), request); child != nil || reasonOf(err) != fence.Workspace {
		t.Fatal(child, err)
	}
	selected, request, base = realFence(t, "touch ran", "", true)
	request.Check = func(context.Context) error { return errors.New("revoked") }
	if child, err := selected.Spawn(context.Background(), request); child != nil || reasonOf(err) != fence.Admission {
		t.Fatal(child, err)
	}
	if entries, err := os.ReadDir(filepath.Join(base, "work")); err != nil || len(entries) != 0 {
		t.Fatal("a refused command ran", entries, err)
	}
}
