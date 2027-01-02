package shell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	"github.com/legrch/farol/pkg/envelope"
)

type fixedClock struct {
	now time.Time
}

func (c fixedClock) Now() time.Time { return c.now }

func validID(id string) bool { return id != "" && !strings.ContainsAny(id, "/ ") }

func TestNewDoesNotReplaceMissingSupport(t *testing.T) {
	root := workspace.Root{
		Path:   "/Users/owner/.farol/computer",
		Device: "1",
		Inode:  "9",
	}
	for name, test := range map[string]struct {
		ctx   context.Context
		clock clock.Clock
		valid func(string) bool
	}{
		"empty":    {context.Background(), fixedClock{}, validID},
		"no-clock": {context.Background(), nil, validID},
		"no-valid": {context.Background(), fixedClock{}, nil},
	} {
		if f, err := New(test.ctx, Config{
			RuntimeID: "runtime",
			Home:      "/Users/owner",
		}, test.clock, root, test.valid); !errors.Is(err, ErrUnavailable) || f != nil {
			t.Fatal(name, "missing support enabled Shell", err)
		}
	}
}

func TestProtectedStateNeedsCanonicalNumericIdentity(t *testing.T) {
	for state, want := range map[workspace.Root]bool{
		{
			Path:   "/Users/owner/.farol",
			Device: "1",
			Inode:  "9",
		}: true,
		{
			Path:   "relative",
			Device: "1",
			Inode:  "9",
		}: false,
		{
			Path:   "/Users/owner/.farol",
			Device: "01",
			Inode:  "9",
		}: false,
		{
			Path:   "/Users/owner/.farol",
			Device: "1",
			Inode:  "x",
		}: false,
		{
			Path:   "/Users/owner/.farol",
			Device: "1",
			Inode:  "0",
		}: false,
	} {
		if got := validProtectedState(state); got != want {
			t.Error(state, got)
		}
	}
}

func TestBashPinIsTheOnlyAcceptedShell(t *testing.T) {
	pin := processclient.ExecutablePin{
		Path:   "/bin/bash",
		SHA256: strings.Repeat("a", 64),
	}
	if got, ok := bash(processclient.RootScopedPlatformSupport{Executables: []processclient.ExecutablePin{{Path: "/usr/bin/git"}, pin}}); !ok || got != pin {
		t.Fatal("bash pin not found", got, ok)
	}
	if _, ok := bash(processclient.RootScopedPlatformSupport{Executables: []processclient.ExecutablePin{{Path: "/bin/zsh"}}}); ok {
		t.Fatal("another shell accepted")
	}
}

func TestScratchRefusesWithoutLiveLifetime(t *testing.T) {
	if scratch, err := newScratch(nil); !errors.Is(err, ErrUnavailable) || scratch.Path != "" {
		t.Fatal("missing lifetime allocated scratch")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if scratch, err := newScratch(ctx); !errors.Is(err, ErrUnavailable) || scratch.Path != "" {
		t.Fatal("cancelled lifetime allocated scratch")
	}
}

func TestSelectRefusesBeforeAnyStepWithoutItsParts(t *testing.T) {
	var nilFactory *Client
	if p, err := nilFactory.Select(context.Background(), capabilityport.SelectShellParams{
		Execution: nil,
		Input:     process.ShellInput{},
	}); p != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("a nil factory selected", err)
	}
	f := &Client{
		clock:    fixedClock{},
		lifetime: context.Background(),
		valid:    validID,
	}
	if p, err := f.Select(context.Background(), capabilityport.SelectShellParams{
		Execution: nil,
		Input:     process.ShellInput{},
	}); p != nil || !errors.Is(err, ErrUnavailable) {
		t.Fatal("a factory without native steps selected", err)
	}
	var _ capabilityport.ShellSelector = f
	_ = authority.RootIdentity{}
}

// Neither an absent nor a refused selection composes a shell. A qualified one
// needs real pinned support, which no unit test supplies.
func TestSelectionIsNoneWithoutQualifiedSupport(t *testing.T) {
	root := workspace.Root{
		Path:   "/Users/owner/.farol/computer",
		Device: "1",
		Inode:  "9",
	}
	for name, config := range map[string]*Config{
		"absent": nil,
		"unsupported": {
			RuntimeID: "runtime",
			Home:      "/Users/owner",
		},
	} {
		if selected, reason := Selection(context.Background(), config, fixedClock{}, root, validID); selected != nil || reason != domain.RefusalConfinementPolicy {
			t.Fatal(name, "composed a shell")
		}
	}
}

func TestNewKeepsTheNativeRefusal(t *testing.T) {
	raw, launch := launchFixture(t)
	config, err := decodeFixture(raw, launch)
	if err != nil {
		t.Fatal(err)
	}
	config.Support.Compiler = "unsupported"
	state := workspace.Root{
		Path:   "/Users/fixture/state",
		Device: "1",
		Inode:  "9",
	}
	_, err = New(t.Context(), *config, fixedClock{}, state, validID)
	var failure *domain.NativeFailure
	if !errors.Is(err, ErrUnavailable) || !errors.As(err, &failure) || failure.Reason != domain.RefusalConfinementPolicy {
		t.Fatalf("lost refusal: %v", err)
	}
}

func TestCacheReleaseStaysInAssignedScratch(t *testing.T) {
	parent := t.TempDir()
	s, err := scratchIn(t.Context(), parent)
	if err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	if err := os.WriteFile(other+"/keep", []byte("kept"), 0400); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, s.Path+"/npm"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go-build", "go-mod", "unrelated"} {
		if err := os.Mkdir(s.Path+"/"+name, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(other, s.Path+"/go-build/nested"); err != nil {
		t.Fatal(err)
	}
	env := []string{"GOCACHE=" + s.Path + "/go-build", "GOMODCACHE=" + other, "npm_config_cache=" + s.Path + "/npm"}
	replaced := s
	replaced.Identity.Inode = "0"
	replaced.releaseCaches(env)
	if _, err := os.Stat(s.Path + "/go-build"); err != nil {
		t.Fatal("removed replacement")
	}
	s.releaseCaches(env)
	if _, err := os.Stat(s.Path + "/go-build"); !os.IsNotExist(err) {
		t.Fatal("assigned build cache remains")
	}
	for _, path := range []string{other + "/keep", s.Path + "/npm", s.Path + "/go-mod", s.Path + "/unrelated"} {
		if _, err := os.Lstat(path); err != nil {
			t.Fatal("removed unrelated entry", err)
		}
	}
}

// CPU evidence: the real compiler over a lease double, synthetic platform
// support and scratch and a qualification that always refuses. No filesystem,
// watchdog, process, package or live connector is exercised.
type neverQualified struct{}

func (neverQualified) Qualify(context.Context, processclient.Command) error {
	return errors.New("CPU fixture cannot launch")
}

// movedClock is a clock that a test moves.
type movedClock struct {
	now time.Time
}

func (c *movedClock) Now() time.Time { return c.now }

// selecting is a Factory with synthetic native steps and its admitted lease.
type selecting struct {
	factory       *Client
	lease         *admitted
	clock         *movedClock
	allocations   int
	preparations  int
	command       processclient.Command
	policy        processclient.SeatbeltSelection
	invocation    process.Invocation
	beforePrepare func()
}

func newSelecting(t *testing.T) *selecting {
	t.Helper()
	return newSelectingWithApproval(t, nil)
}

func newSelectingWithApproval(t *testing.T, configure func(*authority.Approval)) *selecting {
	t.Helper()
	now := &movedClock{now: time.Now()}
	approval := authority.Approval{
		ExpiresAt:    now.now.Add(time.Hour),
		OwnerID:      "owner",
		ComputerID:   "computer",
		Generation:   1,
		FilePolicy:   authority.RootScopedFiles,
		Commands:     authority.WorkspaceCommands,
		Capabilities: []authority.Capability{authority.List, authority.Read, authority.Shell},
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/disposable",
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
			Access:        authority.ReadAccess,
			ShellVerified: true,
		}},
	}
	if configure != nil {
		configure(&approval)
	}
	participant := authority.Participant{
		ParticipantID: "participant",
		Role:          authority.Agent,
		Grant: authority.Grant{
			Identity: authority.Identity{
				OwnerID:   "owner",
				TaskID:    "task",
				SessionID: "session",
			},
			ComputerID:         "computer",
			ComputerGeneration: 1,
			AuthorityID:        "authority",
			Policy: authority.Policy{
				ExpiresAt:    now.now.Add(time.Hour),
				FilePolicy:   approval.FilePolicy,
				Capabilities: []authority.Capability{authority.List, authority.Read, authority.Shell},
				Commands:     authority.WorkspaceCommands,
				Workspaces: []authority.Scope{{
					WorkspaceID: "work",
					Root:        "/disposable",
					Mode:        authority.Subtree,
					Access:      authority.ReadAccess,
				}},
			},
		},
	}
	ceiling := approval.Clone()
	s := &selecting{
		clock: now,
		lease: &admitted{
			snapshot: authority.Snapshot{
				Participant: &participant,
				Approval:    &approval,
			},
			deadline: now.now.Add(10 * time.Minute),
			clock:    now,
			ceiling:  &ceiling,
			reading:  new(bool),
		},
	}
	pin := func(path string) processclient.ExecutablePin {
		return processclient.ExecutablePin{
			Path:   path,
			SHA256: strings.Repeat("a", 64),
		}
	}
	f := &Client{
		lifetime: context.Background(),
		clock:    now,
		valid:    envelope.ValidID,
		protectedState: &processclient.ProtectedBundle{
			Path: "/Users/owner/.farol/computer",
			Identity: authority.RootIdentity{
				Device: "1",
				Inode:  "9",
			},
		},
		config: Config{
			RuntimeID: "shell-runtime",
			Home:      "/Users/owner",
			Support: processclient.RootScopedPlatformSupport{
				Backend:     pin("/app/Farol.app/Contents/Resources/backend"),
				Mechanism:   pin("/usr/bin/sandbox-exec"),
				Executables: []processclient.ExecutablePin{pin("/bin/bash"), pin("/usr/bin/git")},
				ProtectedBundle: &processclient.ProtectedBundle{
					Path: "/app/Farol.app",
					Identity: authority.RootIdentity{
						Device: "1",
						Inode:  "8",
					},
				},
			},
		},
	}
	// Synthetic roots do not exist on disk; the live witness equals the saved pair.
	f.rootIdentity = func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{
			Device: "1",
			Inode:  "2",
		}, nil
	}
	f.scratch = func(ctx context.Context) (Scratch, error) {
		if *s.lease.reading {
			t.Fatal("scratch allocation inside a snapshot")
		}
		deadline, ok := ctx.Deadline()
		if !ok || !deadline.Equal(s.lease.Deadline()) {
			t.Fatal("preparation did not retain the original deadline")
		}
		s.allocations++
		return Scratch{
			Path: "/private/tmp/farol-shell-cpu",
			Identity: authority.RootIdentity{
				Device: "1",
				Inode:  "9",
			},
		}, nil
	}
	f.prepare = func(ctx context.Context, command processclient.Command, policy processclient.SeatbeltSelection, invocation process.Invocation) (clientport.Prepared, error) {
		if *s.lease.reading {
			t.Fatal("preparation inside a snapshot")
		}
		s.preparations++
		s.command, s.policy, s.invocation = command, policy, invocation.Clone()
		if s.beforePrepare != nil {
			s.beforePrepare()
		}
		compiler, err := processclient.NewSeatbelt(policy, neverQualified{})
		if err != nil {
			return nil, err
		}
		command.Environment = compiler.Environment(command.Write)
		preparer, err := processclient.NewPreparer(f.config.RuntimeID, command, compiler, f.clock)
		if err != nil {
			return nil, err
		}
		return preparer.Prepare(ctx, invocation)
	}
	s.factory = f
	return s
}

// selectShell classifies a refused preparation exactly as the process owner does.
func (s *selecting) selectShell(ctx context.Context, request process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
	selection, err := s.factory.Select(ctx, capabilityport.SelectShellParams{
		Execution: s.lease,
		Input:     request,
	})
	if err != nil {
		return nil, nil, process.Preparation(err, context.DeadlineExceeded, context.Canceled)
	}
	return selection.Prepared, selection.Workspace, nil
}

func shellFactoryRequest() process.ShellInput {
	return process.ShellInput{
		Client:      identity.ChatGPT,
		WorkspaceID: "work",
		RelativeCwd: "src",
		Command:     "printf '%s' test",
		Stdin:       "synthetic input\x00\n",
	}
}

func TestConnectorShellGitSettingsFollowExactWorkspaceApproval(t *testing.T) {
	for _, approved := range []bool{false, true} {
		f := newSelectingWithApproval(t, func(a *authority.Approval) {
			a.Workspaces[0].GitHistoryApproved = approved
		})
		_, _, err := f.selectShell(context.Background(), shellFactoryRequest())
		if err != nil {
			t.Fatal(err)
		}
		if f.policy.UserGitSettings != approved {
			t.Fatal("workspace Git settings approval was lost")
		}
	}
}

func TestTheClientNamesTheInvocationModel(t *testing.T) {
	for caller, model := range map[identity.Client]string{
		identity.ChatGPT:     "chatgpt",
		identity.ClaudeLocal: "claude",
		"other":              "",
		"":                   "",
	} {
		f := newSelecting(t)
		request := shellFactoryRequest()
		request.Client = caller
		_, err := f.factory.Select(t.Context(), capabilityport.SelectShellParams{
			Execution: f.lease,
			Input:     request,
		})
		if f.invocation.ModelID != model || (err == nil) != (model != "") {
			t.Fatal(caller, f.invocation.ModelID, err)
		}
	}
}

func TestConnectorShellFactoryUsesOriginalLeaseAndPolicy(t *testing.T) {
	f := newSelecting(t)
	request := shellFactoryRequest()
	deadline := f.lease.Deadline()
	selected, observer, err := f.selectShell(context.Background(), request)
	if err != nil || selected == nil || observer == nil {
		t.Fatal("selection refused", err)
	}
	if f.allocations != 1 || f.preparations != 1 || f.lease.Deadline() != deadline {
		t.Fatal("selection repeated or renewed")
	}
	if f.command.Root != "/disposable" || f.command.Cwd != "/disposable/src" || f.command.RootIdentity != (authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}) ||
		f.command.Executable != "/bin/bash" || f.command.Environment != nil || f.policy.FilePolicy != authority.RootScopedFiles ||
		f.policy.Network != authority.NoNetwork || f.policy.Git != processclient.RootScopedGit || f.policy.Scratch != "/private/tmp/farol-shell-cpu" {
		t.Fatal("crossed root-owned inputs")
	}
	if f.policy.ProtectedState == nil || *f.policy.ProtectedState != *f.factory.protectedState {
		t.Fatal("qualified state did not reach policy")
	}
	if f.invocation.RuntimeID != "shell-runtime" || f.invocation.SessionID != f.lease.Binding().SessionID || f.invocation.ModelID != "chatgpt" ||
		f.invocation.AdmissionID != f.policy.Snapshot.Participant.Grant.AuthorityID ||
		!reflect.DeepEqual(f.invocation.Arguments, []string{"--noprofile", "--norc", "-c", request.Command}) || string(f.invocation.Input) != request.Stdin {
		t.Fatal("invocation did not preserve exact selected input")
	}
	f.lease.snapshot.Approval.Workspaces[0].Root = "/changed"
	if f.policy.Snapshot.Approval.Workspaces[0].Root != "/disposable" || selected.Seal().Root != "/disposable" {
		t.Fatal("captured policy aliases mutable approval")
	}
}

func TestConnectorShellFactoryRefusesInvalidInputBeforeAllocation(t *testing.T) {
	for _, change := range []func(*process.ShellInput){
		func(r *process.ShellInput) { r.WorkspaceID = "unknown" },
		func(r *process.ShellInput) { r.RelativeCwd = "../outside" },
		func(r *process.ShellInput) { r.RelativeCwd = "/outside" },
		func(r *process.ShellInput) { r.RelativeCwd = strings.Repeat("a", 4097) },
		func(r *process.ShellInput) { r.Command = "" },
		func(r *process.ShellInput) { r.Command = "bad\x00command" },
		func(r *process.ShellInput) { r.Command = string([]byte{255}) },
		func(r *process.ShellInput) { r.Command = strings.Repeat("a", 65537) },
		func(r *process.ShellInput) { r.Stdin = strings.Repeat("a", 262145) },
		func(r *process.ShellInput) { r.Write = true },
	} {
		f := newSelecting(t)
		r := shellFactoryRequest()
		change(&r)
		selected, observer, err := f.selectShell(context.Background(), r)
		if err == nil || selected != nil || observer != nil || f.allocations != 0 || f.preparations != 0 {
			t.Fatal("invalid input reached native preparation")
		}
	}
}

func TestConnectorShellFactoryRefusesExpiredRevokedOrCancelledSelection(t *testing.T) {
	for _, stage := range []string{"before", "scratch", "prepare"} {
		for _, mode := range []string{"deadline", "revoked", "cancelled", "removed-workspace", "changed-root"} {
			t.Run(stage+"/"+mode, func(t *testing.T) {
				f := newSelecting(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				change := func() {
					switch mode {
					case "deadline":
						f.clock.now = f.lease.Deadline().Add(time.Millisecond)
					case "revoked":
						f.lease.revoked = true
					case "cancelled":
						cancel()
					case "removed-workspace":
						f.lease.snapshot.Approval.Workspaces = nil
					case "changed-root":
						f.lease.snapshot.Approval.Workspaces[0].RootIdentity.Inode = "replacement"
					}
				}
				switch stage {
				case "before":
					change()
				case "scratch":
					allocate := f.factory.scratch
					f.factory.scratch = func(ctx context.Context) (Scratch, error) {
						scratch, err := allocate(ctx)
						change()
						return scratch, err
					}
				case "prepare":
					f.beforePrepare = change
				}
				selected, observer, err := f.selectShell(ctx, shellFactoryRequest())
				if err == nil || selected != nil || observer != nil {
					t.Fatal("stale authority reached caller")
				}
			})
		}
	}
}

func TestConnectorShellFactoryDoesNotReplaceMissingSupport(t *testing.T) {
	if f, err := New(context.Background(), Config{}, &movedClock{}, workspace.Root{}, envelope.ValidID); err == nil || f != nil {
		t.Fatal("missing support enabled Shell")
	}
}

func TestConnectorShellPreparationClassifiesPredispatchFacts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*authority.Approval)
		change    func(*selecting, *process.ShellInput)
		code      string
	}{
		{
			name:      "legacy-policy",
			configure: func(a *authority.Approval) { a.FilePolicy = authority.FilePolicy("") },
			code:      "PROCESS_PREPARATION_POLICY_MISMATCH",
		},
		{
			name:      "stale-workspace",
			configure: func(a *authority.Approval) { a.Workspaces[0].ShellVerified = false },
			code:      "PROCESS_PREPARATION_WORKSPACE_STALE",
		},
		{
			name:   "scope",
			change: func(_ *selecting, r *process.ShellInput) { r.WorkspaceID = "unapproved" },
			code:   "PROCESS_PREPARATION_SCOPE_REFUSED",
		},
		{
			name:   "deadline",
			change: func(f *selecting, _ *process.ShellInput) { f.clock.now = f.lease.Deadline() },
			code:   "PROCESS_PREPARATION_DEADLINE",
		},
		{
			name: "changed-authorization",
			change: func(f *selecting, _ *process.ShellInput) {
				f.beforePrepare = func() { f.lease.snapshot.Approval.Workspaces[0].RootIdentity.Inode = "replacement" }
			},
			code: "AUTHORITY_COMPUTER_MISMATCH",
		},
		{
			name:   "write-ownership",
			change: func(_ *selecting, r *process.ShellInput) { r.Write = true },
			code:   "AUTHORITY_MUTATION_OWNERSHIP_DENIED",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newSelectingWithApproval(t, tc.configure)
			request := shellFactoryRequest()
			if tc.change != nil {
				tc.change(f, &request)
			}
			selected, observer, err := f.selectShell(context.Background(), request)
			var failure *domain.ProcessFailure
			if selected != nil || observer != nil || !errors.As(err, &failure) || failure.Code != tc.code || failure.Unknown {
				t.Fatal("pre-dispatch fact lost", err)
			}
		})
	}
}

// The two native steps report through one classification: scratch is refused
// before a preparation, and a refused preparation happens once.
func TestConnectorShellPreparationSanitizesStepErrors(t *testing.T) {
	refused := func(code string) error { return &domain.ProcessFailure{Code: code} }
	for _, tc := range []struct {
		name    string
		err     error
		code    string
		outcome string
	}{
		{"policy", fmt.Errorf("synthetic token=fixture-private /private/fixture: %w", refused("PROCESS_PREPARATION_POLICY_MISMATCH")), "PROCESS_PREPARATION_POLICY_MISMATCH", "refused"},
		{"workspace", &domain.ProcessFailure{Code: "PROCESS_PREPARATION_WORKSPACE_STALE"}, "PROCESS_PREPARATION_WORKSPACE_STALE", "refused"},
		{"scope", refused("PROCESS_PREPARATION_SCOPE_REFUSED"), "PROCESS_PREPARATION_SCOPE_REFUSED", "refused"},
		{"changed-policy", refused("PROCESS_PREPARATION_AUTHORIZATION_CHANGED"), "PROCESS_PREPARATION_AUTHORIZATION_CHANGED", "refused"},
		{"deadline", fmt.Errorf("synthetic token=fixture-private: %w", context.DeadlineExceeded), "PROCESS_PREPARATION_DEADLINE", "refused"},
		{"cancelled", context.Canceled, "PROCESS_CANCELLED", "refused"},
		{"authorization", authority.Fail("AUTHORITY_COMPUTER_MISMATCH", "/private/fixture token=fixture-private"), "AUTHORITY_COMPUTER_MISMATCH", "refused"},
		{"native-refused", &domain.ProcessFailure{Code: "PROCESS_NATIVE_REFUSED"}, "PROCESS_NATIVE_REFUSED", "refused"},
		{"unknown", &domain.ProcessFailure{
			Code:    "PROCESS_PREPARATION_UNKNOWN",
			Unknown: true,
		}, "PROCESS_PREPARATION_UNKNOWN", "outcome_unknown"},
		{"native-unknown", &domain.NativeFailure{Unknown: true}, "PROCESS_OUTCOME_UNKNOWN", "outcome_unknown"},
		{"native-filesystem", &domain.NativeFailure{FilesystemUnsupported: true}, "PROCESS_FILESYSTEM_UNSUPPORTED", "refused"},
		{"unknown-filesystem", &domain.NativeFailure{
			Unknown:               true,
			FilesystemUnsupported: true,
		}, "PROCESS_OUTCOME_UNKNOWN", "outcome_unknown"},
		{"raw-secret", errors.New("synthetic token=fixture-private command=private /private/fixture"), "PROCESS_PREPARATION_UNAVAILABLE", "refused"},
		{"contract-secret", &domain.ProcessFailure{Code: "SECRET_TOKEN_FIXTURE_PRIVATE"}, "PROCESS_PREPARATION_UNAVAILABLE", "refused"},
		{"service-secret", &domain.ProcessFailure{Code: "/private/fixture token=fixture-private"}, "PROCESS_PREPARATION_UNAVAILABLE", "refused"},
		{"authority-secret", authority.Fail("SECRET_TOKEN_FIXTURE_PRIVATE", "computer-policy"), "PROCESS_PREPARATION_UNAVAILABLE", "refused"},
		{"unlisted-unknown", &domain.ProcessFailure{
			Code:    "SECRET_TOKEN_FIXTURE_PRIVATE",
			Unknown: true,
		}, "PROCESS_OUTCOME_UNKNOWN", "outcome_unknown"},
	} {
		for step, preparations := range map[string]int{
			"scratch": 0,
			"prepare": 1,
		} {
			t.Run(tc.name+"/"+step, func(t *testing.T) {
				f := newSelecting(t)
				if step == "scratch" {
					f.factory.scratch = func(context.Context) (Scratch, error) { return Scratch{}, tc.err }
				} else {
					f.factory.prepare = func(context.Context, processclient.Command, processclient.SeatbeltSelection, process.Invocation) (clientport.Prepared, error) {
						f.preparations++
						return nil, tc.err
					}
				}
				selected, observer, err := f.selectShell(context.Background(), shellFactoryRequest())
				var failure *domain.ProcessFailure
				if selected != nil || observer != nil || !errors.As(err, &failure) || failure.Code != tc.code || failure.Unknown != (tc.outcome == "outcome_unknown") || err.Error() != tc.code || f.preparations != preparations {
					t.Fatal("classification was lost or leaked")
				}
			})
		}
	}
}

func TestConnectorShellRefusesMissingStateBeforeAllocation(t *testing.T) {
	f := newSelecting(t)
	f.factory.protectedState = nil
	selected, observer, err := f.selectShell(context.Background(), shellFactoryRequest())
	if err == nil || selected != nil || observer != nil || f.allocations != 0 || f.preparations != 0 {
		t.Fatal("missing state reached native preparation")
	}
}

func TestConnectorShellCommandCarriesLiveRootWitnessNotSavedPair(t *testing.T) {
	f := newSelecting(t)
	live := authority.RootIdentity{
		Device: "16777233",
		Inode:  "2",
	}
	measured := ""
	f.factory.rootIdentity = func(path string) (authority.RootIdentity, error) {
		measured = path
		return live, nil
	}
	selected, observer, err := f.selectShell(context.Background(), shellFactoryRequest())
	if err != nil || selected == nil || observer == nil {
		t.Fatal("renumbered device refused Shell selection", err)
	}
	if measured != "/disposable" || f.command.RootIdentity != live {
		t.Fatal("Shell command used the saved pair instead of the live witness")
	}
	f = newSelecting(t)
	f.factory.rootIdentity = func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{}, &domain.ProcessFailure{Code: "PROCESS_WORKSPACE_ROOT_IDENTITY"}
	}
	if selected, _, err := f.selectShell(context.Background(), shellFactoryRequest()); err == nil || selected != nil || f.preparations != 0 {
		t.Fatal("unmeasurable root reached preparation")
	}
}
