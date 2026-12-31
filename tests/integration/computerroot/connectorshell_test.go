package computerroot_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/execution"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectorwire "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	processct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/process"
	nativeprocess "github.com/legrch/farol/apps/engine/modules/computer/infra/process"
	shellinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/shell"
	"github.com/legrch/farol/pkg/envelope"
)

// CPU composition evidence: real connector admission, lease and compiler;
// synthetic platform support/scratch and a qualification that always refuses.
// No filesystem, watchdog, process, package or live connector is exercised.
type shellNeverQualified struct{}

func (shellNeverQualified) Qualify(context.Context, nativeprocess.Command) error {
	return errors.New("CPU fixture cannot launch")
}

type shellFactoryFixture struct {
	factory       *shellTestFactory
	lease         *execution.Lease
	connector     *computerConnector
	access        *connectorJournalFixture
	native        *connectorProcessNativeDouble
	allocations   int
	preparations  int
	command       nativeprocess.Command
	policy        nativeprocess.SeatbeltSelection
	invocation    processsvc.Invocation
	beforePrepare func()
}

func newShellFactoryFixture(t *testing.T) *shellFactoryFixture {
	t.Helper()
	return newShellFactoryFixtureWithApproval(t, nil)
}

func TestConnectorShellGitSettingsFollowExactWorkspaceApproval(t *testing.T) {
	for _, approved := range []bool{false, true} {
		f := newShellFactoryFixtureWithApproval(t, func(a *authority.Approval) {
			a.Workspaces[0].GitHistoryApproved = approved
		})
		_, _, err := f.factory.selectShell(context.Background(), f.lease, shellFactoryRequest())
		if err != nil {
			t.Fatal(err)
		}
		if f.policy.UserGitSettings != approved {
			t.Fatal("workspace Git settings approval was lost")
		}
	}
}

func newShellFactoryFixtureWithApproval(t *testing.T, configure func(*authority.Approval)) *shellFactoryFixture {
	t.Helper()
	s, access, _, native, launch := connectorProcessFixture(t)
	access.approval.FilePolicy = authority.RootScopedFiles
	if configure != nil {
		configure(&access.approval)
	}
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	selectConnectorProcessSlot(t, s, access, launch, "shell")
	lease, err := connectorSlotHandle(t, s).Attachment().Route.Admit(context.Background(), authority.Shell)
	if err != nil {
		t.Fatal(err)
	}
	fixture := &shellFactoryFixture{lease: lease.(*execution.Lease), connector: s, access: access, native: native}
	pin := func(path string) nativeprocess.ExecutablePin {
		return nativeprocess.ExecutablePin{Path: path, SHA256: strings.Repeat("a", 64)}
	}
	f := &shellTestFactory{seam: shellinfra.Fixture{Lifetime: context.Background(), Clock: access.clock, Valid: envelope.ValidID, ProtectedState: &nativeprocess.ProtectedBundle{Path: "/Users/owner/.farol/computer", Identity: authority.RootIdentity{Device: "1", Inode: "9"}}, Config: shellinfra.Config{
		RuntimeID: "shell-runtime", Home: "/Users/owner", Support: nativeprocess.RootScopedPlatformSupport{
			Backend:   pin("/app/Farol.app/Contents/Resources/backend"),
			Mechanism: pin("/usr/bin/sandbox-exec"), Executables: []nativeprocess.ExecutablePin{pin("/bin/bash"), pin("/usr/bin/git")},
			ProtectedBundle: &nativeprocess.ProtectedBundle{Path: "/app/Farol.app", Identity: authority.RootIdentity{Device: "1", Inode: "8"}},
		}}}}
	// Synthetic roots do not exist on disk; the live witness equals the saved pair.
	f.seam.RootIdentity = func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{Device: "1", Inode: "2"}, nil
	}
	f.seam.Scratch = func(ctx context.Context) (shellinfra.Scratch, error) {
		if !native.unlocked() {
			t.Fatal("scratch allocation under an owner lock")
		}
		deadline, ok := ctx.Deadline()
		if !ok || deadline != lease.Deadline() {
			t.Fatal("preparation did not retain the original deadline")
		}
		fixture.allocations++
		return shellinfra.Scratch{Path: "/private/tmp/farol-shell-cpu", Identity: authority.RootIdentity{Device: "1", Inode: "9"}}, nil
	}
	f.seam.Prepare = func(ctx context.Context, command nativeprocess.Command, policy nativeprocess.SeatbeltSelection, invocation processsvc.Invocation) (client.Selected, error) {
		if !native.unlocked() {
			t.Fatal("preparation under an owner lock")
		}
		fixture.preparations++
		fixture.command, fixture.policy, fixture.invocation = command, policy, invocation.Clone()
		if fixture.beforePrepare != nil {
			fixture.beforePrepare()
		}
		compiler, err := nativeprocess.NewSeatbelt(policy, shellNeverQualified{})
		if err != nil {
			return nil, err
		}
		command.Environment = compiler.Environment(command.Write)
		preparer, err := nativeprocess.NewPreparer(f.seam.Config.RuntimeID, command, compiler, f.seam.Clock)
		if err != nil {
			return nil, err
		}
		return preparer.Prepare(ctx, invocation)
	}
	fixture.factory = f
	return fixture
}

// shellTestFactory drives the infra shell Factory through its test seam and
// classifies a refused preparation exactly as the process owner does.
type shellTestFactory struct{ seam shellinfra.Fixture }

func (f *shellTestFactory) selectShell(ctx context.Context, lease computercapability.Execution, request connectorShellRequest) (client.Prepared, client.ObservationWorkspace, error) {
	prepared, workspace, err := f.seam.Factory().Select(ctx, lease, request)
	if err != nil {
		return nil, nil, connectorPreparationFailure(err)
	}
	return prepared, workspace, nil
}

func shellFactoryRequest() connectorShellRequest {
	return connectorShellRequest{WorkspaceID: "work", RelativeCwd: "src", Command: "printf '%s' test", Stdin: "synthetic input\x00\n"}
}

func TestConnectorShellFactoryUsesOriginalLeaseAndPolicy(t *testing.T) {
	f := newShellFactoryFixture(t)
	request := shellFactoryRequest()
	deadline := f.lease.Deadline()
	selected, observer, err := f.factory.selectShell(context.Background(), f.lease, request)
	if err != nil || selected == nil || observer == nil {
		t.Fatal("selection refused", err)
	}
	if f.allocations != 1 || f.preparations != 1 || f.native.spawns != 0 || f.native.journal.reserves != 0 || f.lease.Deadline() != deadline {
		t.Fatal("selection dispatched, reserved or renewed")
	}
	if f.command.Root != "/disposable" || f.command.Cwd != "/disposable/src" || f.command.RootIdentity != (authority.RootIdentity{Device: "1", Inode: "2"}) ||
		f.command.Executable != "/bin/bash" || f.command.Environment != nil || f.policy.FilePolicy != authority.RootScopedFiles ||
		f.policy.Network != authority.NoNetwork || f.policy.Git != nativeprocess.RootScopedGit || f.policy.Scratch != "/private/tmp/farol-shell-cpu" {
		t.Fatal("crossed root-owned inputs")
	}
	if f.policy.ProtectedState == nil || *f.policy.ProtectedState != *f.factory.seam.ProtectedState {
		t.Fatal("qualified state did not reach policy")
	}
	if f.invocation.RuntimeID != "shell-runtime" || f.invocation.SessionID != f.lease.Binding().SessionID || f.invocation.ModelID != "chatgpt" ||
		f.invocation.AdmissionID != f.policy.Snapshot.Participant.Grant.AuthorityID ||
		!reflect.DeepEqual(f.invocation.Arguments, []string{"--noprofile", "--norc", "-c", request.Command}) || string(f.invocation.Input) != request.Stdin {
		t.Fatal("invocation did not preserve exact selected input")
	}
	f.access.approval.Workspaces[0].Root = "/changed"
	if f.policy.Snapshot.Approval.Workspaces[0].Root != "/disposable" || selected.Seal().Root != "/disposable" {
		t.Fatal("captured policy aliases mutable approval")
	}
}

func TestConnectorShellFactoryRefusesInvalidInputBeforeAllocation(t *testing.T) {
	for _, change := range []func(*connectorShellRequest){
		func(r *connectorShellRequest) { r.WorkspaceID = "unknown" },
		func(r *connectorShellRequest) { r.RelativeCwd = "../outside" },
		func(r *connectorShellRequest) { r.RelativeCwd = "/outside" },
		func(r *connectorShellRequest) { r.RelativeCwd = strings.Repeat("a", 4097) },
		func(r *connectorShellRequest) { r.Command = "" },
		func(r *connectorShellRequest) { r.Command = "bad\x00command" },
		func(r *connectorShellRequest) { r.Command = string([]byte{255}) },
		func(r *connectorShellRequest) { r.Command = strings.Repeat("a", 65537) },
		func(r *connectorShellRequest) { r.Stdin = strings.Repeat("a", 262145) },
		func(r *connectorShellRequest) { r.Write = true },
	} {
		f := newShellFactoryFixture(t)
		r := shellFactoryRequest()
		change(&r)
		selected, observer, err := f.factory.selectShell(context.Background(), f.lease, r)
		if err == nil || selected != nil || observer != nil || f.allocations != 0 || f.preparations != 0 {
			t.Fatal("invalid input reached native preparation")
		}
	}
}

func TestConnectorShellFactoryRefusesExpiredRevokedOrCancelledSelection(t *testing.T) {
	for _, stage := range []string{"before", "scratch", "prepare"} {
		for _, mode := range []string{"deadline", "revoked", "cancelled", "removed-workspace", "changed-root"} {
			t.Run(stage+"/"+mode, func(t *testing.T) {
				f := newShellFactoryFixture(t)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				change := func() {
					switch mode {
					case "deadline":
						f.access.clock.now = f.lease.Deadline().Add(time.Millisecond)
					case "revoked":
						f.connector.root.rootState().Withdraw()
					case "cancelled":
						cancel()
					case "removed-workspace":
						f.access.approval.Workspaces = nil
						f.access.PutApproval(f.access.approval)
					case "changed-root":
						f.access.approval.Workspaces[0].RootIdentity.Inode = "replacement"
						f.access.PutApproval(f.access.approval)
					}
				}
				switch stage {
				case "before":
					change()
				case "scratch":
					allocate := f.factory.seam.Scratch
					f.factory.seam.Scratch = func(ctx context.Context) (shellinfra.Scratch, error) {
						scratch, err := allocate(ctx)
						change()
						return scratch, err
					}
				case "prepare":
					f.beforePrepare = change
				}
				selected, observer, err := f.factory.selectShell(ctx, f.lease, shellFactoryRequest())
				if err == nil || selected != nil || observer != nil || f.native.spawns != 0 || f.native.journal.reserves != 0 {
					t.Fatal("stale authority reached caller")
				}
			})
		}
	}
}

func TestConnectorShellFactoryDoesNotReplaceMissingSupport(t *testing.T) {
	if f, err := shellinfra.New(context.Background(), shellinfra.Config{}, &computerClockFixture{}, port.Root{}, envelope.ValidID); err == nil || f != nil {
		t.Fatal("missing support enabled Shell")
	}
}

func TestConnectorShellPreparationClassifiesPredispatchFacts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(*authority.Approval)
		change    func(*shellFactoryFixture, *connectorShellRequest)
		code      string
	}{
		{name: "legacy-policy", configure: func(a *authority.Approval) { a.FilePolicy = authority.FilePolicy("") }, code: "PROCESS_PREPARATION_POLICY_MISMATCH"},
		{name: "stale-workspace", configure: func(a *authority.Approval) { a.Workspaces[0].ShellVerified = false }, code: "PROCESS_PREPARATION_WORKSPACE_STALE"},
		{name: "scope", change: func(_ *shellFactoryFixture, r *connectorShellRequest) { r.WorkspaceID = "unapproved" }, code: "PROCESS_PREPARATION_SCOPE_REFUSED"},
		{name: "deadline", change: func(f *shellFactoryFixture, _ *connectorShellRequest) { f.access.clock.now = f.lease.Deadline() }, code: "PROCESS_PREPARATION_DEADLINE"},
		{name: "changed-authorization", change: func(f *shellFactoryFixture, _ *connectorShellRequest) {
			f.beforePrepare = func() {
				f.access.approval.Workspaces[0].RootIdentity.Inode = "replacement"
				f.access.PutApproval(f.access.approval)
			}
		}, code: "AUTHORITY_COMPUTER_MISMATCH"},
		{name: "write-ownership", change: func(_ *shellFactoryFixture, r *connectorShellRequest) { r.Write = true }, code: "AUTHORITY_MUTATION_OWNERSHIP_DENIED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newShellFactoryFixtureWithApproval(t, tc.configure)
			request := shellFactoryRequest()
			if tc.change != nil {
				tc.change(f, &request)
			}
			selected, observer, err := f.factory.selectShell(context.Background(), f.lease, request)
			var failure *processct.Failure
			if selected != nil || observer != nil || !errors.As(err, &failure) || failure.Code != tc.code || failure.Outcome != "refused" || failure.Retry != "never" || f.native.spawns != 0 || f.native.journal.reserves != 0 {
				t.Fatal("pre-dispatch fact lost or execution attempted", err)
			}
		})
	}
}

func TestConnectorShellPreparationSanitizesScratchErrors(t *testing.T) {
	for _, tc := range connectorPreparationCases() {
		t.Run(tc.name, func(t *testing.T) {
			f := newShellFactoryFixture(t)
			f.factory.seam.Scratch = func(context.Context) (shellinfra.Scratch, error) { return shellinfra.Scratch{}, tc.err }
			selected, observer, err := f.factory.selectShell(context.Background(), f.lease, shellFactoryRequest())
			var failure *processct.Failure
			if selected != nil || observer != nil || !errors.As(err, &failure) || failure.Code != tc.code || failure.Outcome != tc.outcome || failure.Retry != "never" || err.Error() != tc.code || f.preparations != 0 {
				t.Fatal("scratch classification was lost or leaked")
			}
		})
	}
}

func TestConnectorShellRefusesMissingStateBeforeAllocation(t *testing.T) {
	f := newShellFactoryFixture(t)
	f.factory.seam.ProtectedState = nil
	selected, observer, err := f.factory.selectShell(context.Background(), f.lease, shellFactoryRequest())
	if err == nil || selected != nil || observer != nil || f.allocations != 0 || f.preparations != 0 {
		t.Fatal("missing state reached native preparation")
	}
}

func TestConnectorShellCommandCarriesLiveRootWitnessNotSavedPair(t *testing.T) {
	f := newShellFactoryFixture(t)
	live := authority.RootIdentity{Device: "16777233", Inode: "2"}
	measured := ""
	f.factory.seam.RootIdentity = func(path string) (authority.RootIdentity, error) {
		measured = path
		return live, nil
	}
	selected, observer, err := f.factory.selectShell(context.Background(), f.lease, shellFactoryRequest())
	if err != nil || selected == nil || observer == nil {
		t.Fatal("renumbered device refused Shell selection", err)
	}
	if measured != "/disposable" || f.command.RootIdentity != live {
		t.Fatal("Shell command used the saved pair instead of the live witness")
	}
	f = newShellFactoryFixture(t)
	f.factory.seam.RootIdentity = func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{}, connectorProcessRefusal("PROCESS_WORKSPACE_ROOT_IDENTITY")
	}
	if selected, _, err := f.factory.selectShell(context.Background(), f.lease, shellFactoryRequest()); err == nil || selected != nil || f.preparations != 0 {
		t.Fatal("unmeasurable root reached preparation")
	}
}

// This exercises the common foreground entry point with the real connector
// authority owners and synthetic native process, not a live Shell process.
func TestForegroundShellUsesCurrentConnectorOnce(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	request := connectorShellRequest{WorkspaceID: "work", RelativeCwd: ".", Command: "synthetic command"}
	current := connectorEndpointOf(t, s).opened(t).Execution
	wrong := current
	wrong.Generation = "999"
	if _, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), wrong, "foreground-wrong", "call-wrong", request, native.selectShell); err == nil {
		t.Fatal("foreign connector execution admitted")
	}
	if native.spawns != 0 || journal.reserves != 0 || len(native.requests) != 0 {
		t.Fatal("wrong owner reached the producer")
	}
	if _, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "foreground-no-producer", "call-no-producer", request, nil); err == nil {
		t.Fatal("unqualified producer admitted")
	}
	if native.spawns != 0 || journal.reserves != 0 {
		t.Fatal("missing producer caused an effect")
	}
	result, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "foreground-process", "foreground-call", request, native.selectShell)
	if err != nil || result == nil || result.OperationID != "foreground-process" || result.Handle != native.Handle() {
		t.Fatalf("unexpected foreground result: %#v %v", result, err)
	}
	if native.spawns != 1 || journal.reserves != 1 || len(native.requests) != 1 {
		t.Fatal("foreground did not use exactly one original owner")
	}
	if _, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "foreground-process", "foreground-call", request, native.selectShell); err == nil {
		t.Fatal("reused foreground operation admitted")
	}
	if native.spawns != 1 || journal.reserves != 1 {
		t.Fatal("foreground operation was replayed")
	}
}

// startQualifiedShell starts one shell process on slot for current.
func (s *computerConnector) startQualifiedShell(ctx context.Context, slot *connectorSlot, current connectorwire.Execution, operation, call string, request connectorShellRequest, selectLaunch computercapability.ShellSelection) (*processct.StartResponse, error) {
	on := processsvc.For(s.Commands().Connector(), s.SlotPort(slot), processsvc.SelectShell(selectLaunch, processct.ServiceFailure))
	shell := on.ForShell(func(ctx context.Context) error { return s.Confirm(slot)(ctx, current) })
	return processct.ConnectorShell(shell.Shell(ctx, processsvc.ShellCommand{OperationID: operation, CallID: call, Input: request}))
}
