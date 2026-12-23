package process

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/infra/fence"
)

// The compiler, seal and state of the Linux route over a host and a process
// that are values. infra/fence proves the kernel's part.
func fenceFixture(t *testing.T) (Fence, Command, SeatbeltSelection, processsvc.Invocation, func(string) (authority.RootIdentity, error)) {
	t.Helper()
	s, command := rootScopedFixture(t)
	system := fence.System{Engine: fence.Pin{Path: "/opt/farol/farol", SHA256: strings.Repeat("e", 64)}, Trees: []string{"/usr"},
		Tools: []fence.Pin{{Path: "/usr/bin/bash", SHA256: strings.Repeat("a", 64)}, {Path: "/usr/bin/git", SHA256: strings.Repeat("b", 64)}},
		Files: []fence.File{{Path: "/dev/null", Write: true}}, Path: []string{"/usr/local/bin", "/usr/bin"}}
	s.MechanismSHA256, s.Scratch = system.Engine.SHA256, "/tmp/farol-shell-1"
	s.ProtectedState = &ProtectedBundle{Path: "/owner/home/.farol/computer", Identity: authority.RootIdentity{Device: "1", Inode: "8"}}
	s.Executables = nil
	for _, tool := range system.Tools {
		s.Executables = append(s.Executables, ExecutablePin(tool))
	}
	command.Executable, command.ExecutableSHA256 = system.Tools[0].Path, system.Tools[0].SHA256
	command.Environment, command.Binding, command.Args, command.Input = nil, nil, nil, nil
	invocation := processsvc.Invocation{RuntimeID: "cli", SessionID: "session", ModelID: "model", AdmissionID: "authority", Arguments: []string{"-c", "true"}, Input: []byte("in")}
	identity := func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{Device: "1", Inode: "31"}, nil
	}
	return Fence{RuntimeID: "cli", System: system, Lifetime: context.Background(), Clock: &testClock{value: time.Now()}}, command, s, invocation, identity
}

func reasonOf(err error) string {
	var native *processsvc.NativeFailure
	if !errors.As(err, &native) || native == nil || native.Unknown {
		return ""
	}
	return string(native.Reason)
}

func TestFencedPlanCarriesExactlyTheApproval(t *testing.T) {
	config, command, s, invocation, identity := fenceFixture(t)
	addRootScope(&s, "tools", "/approved/tools", authority.ReadAccess)
	s.Snapshot.Approval.Workspaces[0].GitHistoryApproved, s.UserGitSettings = true, true
	for _, write := range []bool{false, true} {
		command.Write = write
		selected, err := newFenced(context.Background(), config, command, s, invocation, identity)
		if err != nil {
			t.Fatal(err)
		}
		prepared := selected.(*fencedSelected)
		plan, _, err := prepared.policy.compile(s.Snapshot, prepared.command)
		if err != nil {
			t.Fatal(err)
		}
		access := fence.Read
		if write {
			access = fence.Write
		}
		if want := []fence.Tree{{Path: "/approved/work/project", Device: 1, Inode: 31, Access: access}, {Path: "/approved/tools", Device: 1, Inode: 31, Access: fence.Read}}; !slices.Equal(plan.Roots, want) {
			t.Fatal(write, plan.Roots)
		}
		if plan.Scratch != (fence.Tree{Path: "/tmp/farol-shell-1", Device: 1, Inode: 9, Access: fence.Private}) || !slices.Equal(plan.System, []string{"/usr"}) ||
			plan.Cwd != command.Cwd || !slices.Equal(plan.Arguments, invocation.Arguments) || plan.Executable != config.System.Tools[0] {
			t.Fatalf("%+v", plan)
		}
		if want := []fence.File{{Path: "/dev/null", Write: true}, {Path: "/owner/home/.gitconfig"}, {Path: "/owner/home/.config/git/config"},
			{Path: "/owner/home/.config/git/ignore"}, {Path: "/owner/home/.config/git/attributes"}}; !slices.Equal(plan.Files, want) {
			t.Fatal(plan.Files)
		}
		if want := []fence.Shield{{Path: "/owner/home/.farol/computer"}, {Path: "/opt/farol/farol", WriteOnly: true}}; !slices.Equal(plan.Shields, want) {
			t.Fatal(plan.Shields)
		}
		locks := map[bool]string{false: "0", true: "1"}[write]
		if want := []string{"HOME=/owner/home", "TMPDIR=/tmp/farol-shell-1", "XDG_CONFIG_HOME=/owner/home/.config", "PATH=/usr/local/bin:/usr/bin", "GIT_TERMINAL_PROMPT=0",
			"GIT_OPTIONAL_LOCKS=" + locks, "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "PYTHONDONTWRITEBYTECODE=1", "PYTHONNOUSERSITE=1"}; !slices.Equal(plan.Environment, want) {
			t.Fatal(plan.Environment)
		}
		if seal := selected.Seal(); seal.Root != command.Root || seal.Cwd != command.Cwd || seal.RootIdentity != command.RootIdentity || seal.Write != write || len(seal.Digest) != 64 {
			t.Fatal(seal)
		}
		if got := selected.Invocation(); !reflect.DeepEqual(got, invocation) {
			t.Fatal(got)
		}
		if !prepared.MatchesPolicy(s.Snapshot) {
			t.Fatal("the same policy does not match")
		}
	}
}

func TestFencedRefusesWhatItCannotEnforce(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*Fence, *Command, *SeatbeltSelection, *processsvc.Invocation)
		reason string
	}{
		"approved exclusion": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			s.Snapshot.Approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/approved/work/project/not-there-yet"}}
		}, fence.Confined},
		"task exclusion": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			s.Snapshot.Participant.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "other", Path: "/APPROVED/work/project/private"}}
		}, fence.Confined},
		"state in a root": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			s.ProtectedState.Path = "/approved/work/project/state"
		}, fence.Confined},
		"no state": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) { s.ProtectedState = nil }, fence.Confined},
		"approved network": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			s.Network = authority.ApprovedNetwork
		}, fence.Confined},
		"legacy policy": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			s.FilePolicy = authority.LegacyProtectedFiles
		}, fence.Confined},
		"git settings": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) { s.UserGitSettings = true }, fence.Confined},
		"other tool": {func(_ *Fence, c *Command, _ *SeatbeltSelection, _ *processsvc.Invocation) {
			c.Executable = "/usr/bin/other"
		}, fence.Confined},
		"other engine": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			s.MechanismSHA256 = strings.Repeat("f", 64)
		}, fence.Confined},
		"stale generation": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			s.Snapshot.Approval.Generation++
		}, fence.Confined},
		"no commands": {func(_ *Fence, _ *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			s.Snapshot.Approval.Commands = authority.NoCommands
		}, fence.Confined},
		"cwd outside": {func(_ *Fence, c *Command, _ *SeatbeltSelection, _ *processsvc.Invocation) {
			c.Cwd = "/approved/work/other"
		}, fence.Confined},
		"no task ownership": {func(_ *Fence, c *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			c.Write, s.Snapshot.Participant.MutationOwnership = true, authority.NoOwnership
		}, fence.Confined},
		"other admission": {func(_ *Fence, _ *Command, _ *SeatbeltSelection, i *processsvc.Invocation) { i.AdmissionID = "other" }, fence.Confined},
		"other runtime":   {func(_ *Fence, _ *Command, _ *SeatbeltSelection, i *processsvc.Invocation) { i.RuntimeID = "other" }, fence.Admission},
		"given environment": {func(_ *Fence, c *Command, _ *SeatbeltSelection, _ *processsvc.Invocation) {
			c.Environment = []string{"A=1"}
		}, fence.Admission},
		"replaced root": {func(_ *Fence, c *Command, s *SeatbeltSelection, _ *processsvc.Invocation) {
			c.Root, c.Cwd = "/approved/work/project", "/approved/work/project"
			s.Snapshot.Approval.Workspaces[0].Root = c.Root
		}, fence.Workspace},
	} {
		config, command, s, invocation, identity := fenceFixture(t)
		test.change(&config, &command, &s, &invocation)
		if selected, err := newFenced(context.Background(), config, command, s, invocation, identity); selected != nil || reasonOf(err) != test.reason {
			t.Errorf("%s: %v %q", name, err, reasonOf(err))
		}
	}
	config, command, s, invocation, _ := fenceFixture(t)
	if selected, err := newFenced(context.Background(), config, command, s, invocation, func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{}, errors.New("gone")
	}); selected != nil || reasonOf(err) != fence.Workspace {
		t.Fatal(err)
	}
}

func TestFencedFollowsTheCurrentPolicy(t *testing.T) {
	config, command, s, invocation, identity := fenceFixture(t)
	selected, err := newFenced(context.Background(), config, command, s, invocation, identity)
	if err != nil {
		t.Fatal(err)
	}
	current := func(change func(*authority.Participant, *authority.Approval)) port.AccessSnapshot {
		p, a := *s.Snapshot.Participant, s.Snapshot.Approval.Clone()
		p.Grant = p.Grant.Clone()
		change(&p, &a)
		return port.AccessSnapshot{Participant: &p, Approval: &a}
	}
	bound := selected.(client.PolicyBound)
	if !bound.MatchesPolicy(current(func(*authority.Participant, *authority.Approval) {})) {
		t.Fatal("an equal policy does not match")
	}
	for name, change := range map[string]func(*authority.Participant, *authority.Approval){
		"generation":  func(p *authority.Participant, a *authority.Approval) { p.Grant.ComputerGeneration++; a.Generation++ },
		"participant": func(p *authority.Participant, _ *authority.Approval) { p.ParticipantID = "other" },
		"exclusion": func(_ *authority.Participant, a *authority.Approval) {
			a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/approved/work/project/x"}}
		},
		"removed": func(_ *authority.Participant, a *authority.Approval) { a.Workspaces = nil },
		"wider": func(p *authority.Participant, a *authority.Approval) {
			p.Grant.Workspaces = append(p.Grant.Workspaces, authority.Scope{WorkspaceID: "more", Root: "/more", Mode: authority.Subtree, Access: authority.ReadAccess})
			a.Workspaces = append(a.Workspaces, authority.ApprovedWorkspace{WorkspaceID: "more", Root: "/more", Access: authority.ReadAccess, ShellVerified: true, RootIdentity: authority.RootIdentity{Device: "1", Inode: "5"}})
		},
	} {
		if bound.MatchesPolicy(current(change)) {
			t.Error(name, "still matches")
		}
	}
	if bound.MatchesPolicy(port.AccessSnapshot{}) {
		t.Error("no policy matches")
	}
}

type fencedDouble struct {
	result fence.Result
	kill   error
	ended  chan struct{}
	once   sync.Once
}

func (d *fencedDouble) Wait() (fence.Result, error) { <-d.ended; return d.result, nil }
func (d *fencedDouble) Kill() error                 { d.once.Do(func() { close(d.ended) }); return d.kill }

func fencedSpawn(t *testing.T, start func(context.Context, fence.Launch) (fencedProcess, error)) (processsvc.Child, string, error) {
	t.Helper()
	config, command, s, invocation, identity := fenceFixture(t)
	s.Scratch = filepath.Join(t.TempDir(), "farol-shell-1")
	if err := os.Mkdir(s.Scratch, 0o700); err != nil {
		t.Fatal(err)
	}
	selected, err := newFenced(context.Background(), config, command, s, invocation, identity)
	if err != nil {
		t.Fatal(err)
	}
	boundary := selected.(*fencedSelected).boundary.(*fenceBoundary)
	boundary.start, boundary.tools = start, func(context.Context) ([]fence.Pin, error) { return config.System.Tools, nil }
	child, err := selected.Spawn(context.Background(), client.Spawn{Deadline: config.Clock.Now().Add(time.Minute), Check: func(context.Context) error { return nil }})
	return child, s.Scratch, err
}

func TestFencedChildKeepsTheProcessContract(t *testing.T) {
	seven := 7
	for name, test := range map[string]struct {
		result     fence.Result
		supervisor processsvc.SupervisorState
		group      processsvc.Cleanup
		state      processsvc.State
		removed    bool
	}{
		"exited":     {fence.Result{Exited: true, Code: &seven, Drained: true, Clean: true, Supervised: true}, processsvc.SupervisorExited, processsvc.CleanupConfirmed, processsvc.Exited, true},
		"signalled":  {fence.Result{Exited: true, Signal: 15, Drained: true, Clean: true, Supervised: true}, processsvc.SupervisorExited, processsvc.CleanupConfirmed, processsvc.Exited, true},
		"left":       {fence.Result{Exited: true, Code: &seven, Drained: true, Supervised: true}, processsvc.SupervisorExited, processsvc.CleanupUnverified, processsvc.Exited, false},
		"undrained":  {fence.Result{Exited: true, Code: &seven, Supervised: true}, processsvc.SupervisorUnknown, processsvc.CleanupUnverified, processsvc.Unknown, false},
		"unobserved": {fence.Result{}, processsvc.SupervisorUnknown, processsvc.CleanupUnverified, processsvc.Unknown, false},
	} {
		double := &fencedDouble{result: test.result, ended: make(chan struct{})}
		child, scratch, err := fencedSpawn(t, func(_ context.Context, launch fence.Launch) (fencedProcess, error) {
			if err := launch.Check(); err != nil {
				return nil, err
			}
			_, _ = launch.Stdout.Write([]byte("out"))
			return double, nil
		})
		if err != nil {
			t.Fatal(name, err)
		}
		if out, err := child.Read(context.Background(), processsvc.Window{}); err != nil || out.Supervisor != processsvc.SupervisorRunning || out.Root != processsvc.RootRunning || string(out.Stdout) != "out" {
			t.Fatal(name, out, err)
		}
		receipt, err := child.Cancel(context.Background())
		if err != nil || receipt.Status != processsvc.CancelRequested {
			t.Fatal(name, receipt, err)
		}
		if err := child.(processsvc.ChildCompletion).WaitForCompletion(context.Background()); err != nil {
			t.Fatal(name, err)
		}
		out, err := child.Read(context.Background(), processsvc.Window{})
		if err != nil || out.Supervisor != test.supervisor || out.GroupCleanup != test.group || out.DescendantCleanup != processsvc.CleanupUnverified || out.Completed() != test.state || out.ExitSignal != test.result.Signal {
			t.Fatalf("%s: %+v %v", name, out, err)
		}
		if _, err := os.Stat(scratch); os.IsNotExist(err) != test.removed {
			t.Fatal(name, "private directory", err)
		}
	}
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
		var native *processsvc.NativeFailure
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
	selected, err := newFenced(context.Background(), config, command, s, invocation, identity)
	if err != nil {
		t.Fatal(err)
	}
	prepared := selected.(*fencedSelected)
	b := prepared.boundary.(*fenceBoundary)
	started := false
	b.start = func(context.Context, fence.Launch) (fencedProcess, error) {
		started = true
		return nil, fence.ErrUnknown
	}
	b.tools = func(context.Context) ([]fence.Pin, error) { return config.System.Tools[:1], nil }
	now, check := config.Clock.Now(), func(context.Context) error { return nil }
	for name, test := range map[string]struct {
		request client.Spawn
		reason  string
	}{
		"expired":       {client.Spawn{Deadline: now, Check: check}, fence.Admission},
		"too long":      {client.Spawn{Deadline: now.Add(authority.ProcessExecutionLifetime + time.Second), Check: check}, fence.Admission},
		"no check":      {client.Spawn{Deadline: now.Add(time.Second)}, fence.Admission},
		"changed tools": {client.Spawn{Deadline: now.Add(time.Second), Check: check}, fence.Executable},
	} {
		if child, err := b.StartLease(context.Background(), prepared.command, test.request, output{}, output{}); child != nil || reasonOf(err) != test.reason {
			t.Error(name, err)
		}
	}
	if child, err := b.Start(context.Background(), prepared.command, check, output{}, output{}); child != nil || reasonOf(err) != fence.Admission {
		t.Error("a start without a lease", err)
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
func realFence(t *testing.T, script, input string, write bool) (*fencedSelected, client.Spawn, string) {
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
		identity, err := LiveRootIdentity(filepath.Join(base, name))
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
	s.ProtectedState = &ProtectedBundle{Path: state, Identity: stateIdentity}
	command.Root, command.RootIdentity = at("work")
	command.Cwd, command.Write, command.Executable, command.ExecutableSHA256 = command.Root, write, system.Tools[0].Path, system.Tools[0].SHA256
	s.Snapshot.Approval.Workspaces[0].Root, s.Snapshot.Participant.Grant.Workspaces[0].Root = command.Root, command.Root
	invocation.Arguments, invocation.Input = []string{"--noprofile", "--norc", "-c", script}, []byte(input)
	selected, err := NewFenced(context.Background(), config, command, s, invocation)
	if err != nil {
		t.Fatal(err)
	}
	return selected.(*fencedSelected), client.Spawn{Deadline: config.Clock.Now().Add(time.Minute), Check: func(context.Context) error { return nil }}, base
}

func finished(t *testing.T, child processsvc.Child) *processsvc.Observation {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := child.(processsvc.ChildCompletion).WaitForCompletion(ctx); err != nil {
		t.Fatal(err)
	}
	out, err := child.Read(ctx, processsvc.Window{})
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
	if out.ExitCode == nil || *out.ExitCode != 5 || !strings.HasPrefix(string(out.Stdout), "one\nhook\n") || out.Completed() != processsvc.Exited || out.GroupCleanup != processsvc.CleanupConfirmed {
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
		if out, err := child.Read(context.Background(), processsvc.Window{}); err != nil || string(out.Stdout) == "ready\n" {
			break
		}
		if time.Now().After(limit) {
			t.Fatal("no output")
		}
	}
	receipt, err := child.Cancel(context.Background())
	if err != nil || receipt.Status != processsvc.CancelRequested {
		t.Fatal(receipt, err)
	}
	if out := finished(t, child); out.ExitSignal != 15 || !out.CancelRequested || out.GroupCleanup != processsvc.CleanupConfirmed || out.Completed() != processsvc.Exited {
		t.Fatalf("%+v", out)
	}
	if receipt, err := child.Cancel(context.Background()); err != nil || receipt.Status != processsvc.CancelRequested {
		t.Fatal("the original answer changed", receipt, err)
	}

	selected, request, _ = realFence(t, "yes", "", false)
	if child, err = selected.Spawn(context.Background(), request); err != nil {
		t.Fatal(err)
	}
	if out := finished(t, child); !out.OutputLimitReached || out.StdoutBytes+out.StderrBytes != processsvc.MaximumOutput || !out.CancelRequested || out.GroupCleanup != processsvc.CleanupConfirmed {
		t.Fatalf("%v %v %+v", out.StdoutBytes, out.OutputLimitReached, out.GroupCleanup)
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
