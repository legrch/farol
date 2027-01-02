package computerroot_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
)

// CPU composition evidence: real connector admission and lease, and a
// selection of the suite's own with a qualification that always refuses.
// No filesystem, watchdog, process, package or live connector is exercised.
type shellNeverQualified struct{}

func (shellNeverQualified) Qualify(context.Context, processclient.Command) error {
	return errors.New("CPU fixture cannot launch")
}

// askShellLease reads the lease as the shell selection does.
func askShellLease(ctx context.Context, lease capabilityport.Execution) error {
	return lease.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: lease.Binding().ParticipantID,
		Inspect:       func(authority.Snapshot) error { return nil },
	})
}

// The package of the shell selection proves what it does with a lease. Here the
// real connector admits and calls it: nothing is spawned or reserved and no
// owner lock is held, and the real lease refuses what has gone stale.
func TestConnectorShellSelectionReservesNothingOutsideOwnerLocks(t *testing.T) {
	s, access, journal, native := rootScopedShellFixture(t)
	calls := 0
	selection := shellDouble(func(ctx context.Context, lease capabilityport.Execution, request connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		calls++
		if !native.unlocked() {
			t.Fatal("selection under an owner lock")
		}
		if err := askShellLease(ctx, lease); err != nil {
			return nil, nil, err
		}
		command := processclient.Command{
			WorkspaceID: "work",
			Root:        "/disposable",
			Cwd:         "/disposable",
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
			Executable:       "/bin/bash",
			ExecutableSHA256: strings.Repeat("a", 64),
		}
		preparer, err := processclient.NewPreparer("shell-runtime", command, shellNeverQualified{}, s.Clock)
		if err != nil {
			return nil, nil, err
		}
		prepared, err := preparer.Prepare(ctx, process.Invocation{
			RuntimeID:   "shell-runtime",
			SessionID:   lease.Binding().SessionID,
			ModelID:     "chatgpt",
			AdmissionID: "admission",
			Arguments:   []string{"-c", request.Command},
		})
		if err != nil {
			return nil, nil, err
		}
		if !native.unlocked() || native.spawns != 0 || journal.reserves != 0 {
			t.Fatal("selection dispatched, reserved or ran under an owner lock")
		}
		return prepared, native, nil
	})
	lease, err := connectorSlotHandle(t, s).Attachment().Route.Admit(context.Background(), authority.Shell)
	if err != nil {
		t.Fatal(err)
	}
	request := connectorShellRequest{
		WorkspaceID: "work",
		RelativeCwd: ".",
		Command:     "synthetic command",
	}
	prepared, workspace, err := selection(context.Background(), lease, request)
	if err != nil || prepared == nil || workspace == nil || native.spawns != 0 || journal.reserves != 0 {
		t.Fatal("selection refused, dispatched or reserved", err)
	}
	// The connector calls it: a refusal after the same steps leaves nothing.
	refusing := shellDouble(func(ctx context.Context, lease capabilityport.Execution, request connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		if _, _, err := selection(ctx, lease, request); err != nil {
			t.Fatal(err)
		}
		return nil, nil, connectorProcessRefusal("PROCESS_PREPARATION_SCOPE_REFUSED")
	})
	current := connectorEndpointOf(t, s).opened(t).Execution
	out, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "selection-operation", "selection-call", request, refusing)
	if out != nil || err == nil || calls != 2 || native.spawns != 0 || journal.reserves != 0 {
		t.Fatal("connector selection caused an effect", calls, err)
	}

	for mode, code := range map[string]string{
		"deadline":          "AUTHORITY_EXPIRED",
		"revoked":           "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		"cancelled":         "WORKSPACE_REQUEST_CANCELLED",
		"removed-workspace": "AUTHORITY_COMPUTER_MISMATCH",
		"changed-root":      "AUTHORITY_COMPUTER_MISMATCH",
	} {
		t.Run(mode, func(t *testing.T) {
			s, access, _, _ = rootScopedShellFixture(t)
			lease, err := connectorSlotHandle(t, s).Attachment().Route.Admit(context.Background(), authority.Shell)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if err := askShellLease(ctx, lease); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "deadline":
				access.clock.now = lease.Deadline().Add(time.Millisecond)
			case "revoked":
				s.root.rootState().Withdraw()
			case "cancelled":
				cancel()
			case "removed-workspace":
				access.approval.Workspaces = nil
				access.PutApproval(access.approval)
			case "changed-root":
				access.approval.Workspaces[0].RootIdentity.Inode = "replacement"
				access.PutApproval(access.approval)
			}
			err = askShellLease(ctx, lease)
			var denied *domain.AuthorityFailure
			if !errors.As(err, &denied) || denied.Code != code {
				t.Fatal("stale lease answered", err)
			}
		})
	}
}

// rootScopedShellFixture is a connector whose slot is open under a root-scoped
// approval with a shell.
func rootScopedShellFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *connectorProcessJournalDouble, *connectorProcessNativeDouble) {
	t.Helper()
	s, access, journal, native, launch := connectorProcessFixture(t)
	access.approval.FilePolicy = authority.RootScopedFiles
	access.PutApproval(access.approval)
	launch.Publication = s.root.approve(access.approval)
	selectConnectorProcessSlot(t, s, access, launch, "shell")
	return s, access, journal, native
}

// This exercises the common foreground entry point with the real connector
// authority owners and synthetic native process, not a live Shell process.
func TestForegroundShellUsesCurrentConnectorOnce(t *testing.T) {
	s, journal, native, _ := processWireFixture(t)
	request := connectorShellRequest{
		WorkspaceID: "work",
		RelativeCwd: ".",
		Command:     "synthetic command",
	}
	current := connectorEndpointOf(t, s).opened(t).Execution
	wrong := current
	wrong.Generation = "999"
	if _, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), wrong, "foreground-wrong", "call-wrong", request, shellDouble(native.selectShell)); err == nil {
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
	result, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "foreground-process", "foreground-call", request, shellDouble(native.selectShell))
	if err != nil || result == nil || result.Handle != native.Handle() {
		t.Fatalf("unexpected foreground result: %#v %v", result, err)
	}
	if native.spawns != 1 || journal.reserves != 1 || len(native.requests) != 1 {
		t.Fatal("foreground did not use exactly one original owner")
	}
	if _, err := s.startQualifiedShell(context.Background(), connectorSlotHandle(t, s), current, "foreground-process", "foreground-call", request, shellDouble(native.selectShell)); err == nil {
		t.Fatal("reused foreground operation admitted")
	}
	if native.spawns != 1 || journal.reserves != 1 {
		t.Fatal("foreground operation was replayed")
	}
}

// startQualifiedShell starts one shell process on slot for current.
func (s *computerConnector) startQualifiedShell(ctx context.Context, slot *connectorSlot, current identity.Execution, operation, call string, request connectorShellRequest, selectLaunch capabilityport.ShellSelector) (*processsvc.StartProcessResult, error) {
	on := processsvc.For(s.Runs(), s.SlotPort(slot), selectLaunch)
	start := on.ForStart(func(ctx context.Context) error { return s.Confirm(slot)(ctx, current) })
	out, err := start.StartProcess(ctx, processsvc.StartProcessCommand{
		OperationID: operation,
		CallID:      call,
		Input:       request,
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
