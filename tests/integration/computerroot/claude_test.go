package computerroot_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	grantcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/grant"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/claude"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	wire "github.com/legrch/farol/gen/desktop/v1"
	holding "github.com/legrch/farol/tests/support/admission"
)

const localFolder = "11111111-1111-4111-8111-111111111111"

// The saved choice and sandbox evidence are fixtures. The domain intersection,
// both participants, access Store, mutation journal and command ledger are real.
// The endpoint and child are doubles. No shell or native sandbox runs.
type localChoice struct {
	grant       claude.Grant
	invalidated bool
}

func (c *localChoice) Project(raw authority.Approval) *authority.Approval {
	approval, ok := claude.Approve(c.grant, raw, map[string]bool{localFolder: !c.invalidated})
	if !ok {
		return nil
	}
	return &approval
}

type pairedSlots struct {
	*participantConnectorFixture
	primary *computerConnector
	local   *computerConnector
	choice  *localChoice
	child   *processWireNative
}

func openPair(t *testing.T, access authority.Access, commands authority.Commands) *pairedSlots {
	t.Helper()
	f := newParticipantConnectorFixture(t)
	a := f.approval.Clone()
	a.Generation++
	a.FilePolicy = authority.RootScopedFiles
	a.Commands = authority.FullCommands
	a.Network = authority.ApprovedNetwork
	a.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Search, authority.Verify, authority.Write, authority.Shell}
	a.Workspaces[0].Access = authority.WriteAccess
	a.Workspaces[0].ShellVerified = true
	chosen := a.Workspaces[0]
	chosen.WorkspaceID = localFolder
	chosen.Root = "/selected"
	chosen.RootIdentity.Inode = "3"
	chosen.GitHistoryApproved = true
	a.Workspaces = append(a.Workspaces, chosen)
	f.approve(t, a)
	f.renewable = true
	primary, endpoint := f.connector(t, "backend")
	deps, records, _ := chatMutationDependencies()
	journal := &connectorProcessJournalDouble{chatMutationJournal: records}
	_, real := disposableMutations(t)
	deps.Repository = connectorProcessRealStore{real, journal}
	var err error
	primary.root.mutations, err = settingsMutations(primary.root, deps)
	if err != nil {
		t.Fatal(err)
	}
	child := &processWireNative{connectorProcessNativeDouble: &connectorProcessNativeDouble{
		s:         primary,
		journal:   journal,
		completed: make(chan struct{}),
		waiting:   make(chan struct{}),
		seal: process.Seal{
			Digest: strings.Repeat("a", 64),
			Full:   true,
			Write:  true,
			Cwd:    "/disposable",
		},
		terminal: true,
	}}
	primary.root.processes = shellDouble(child.selectShell)
	choice := &localChoice{grant: claude.Default()}
	link, err := container.NewLocalConnector(primary.ConnectorParts, nil, grantcap.Deps{
		Store:     accessrepo.NewPublication(func() accessrepo.Held { return f.store }),
		ProfileID: f.binding.ProfileID,
		Clock:     f.clock,
	}, choice, holding.Restriction(f.store))
	if err != nil {
		t.Fatal(err)
	}
	local := &computerConnector{
		Connector: link,
		root:      primary.root,
	}
	other := connectorComposition(t)
	local.Dial = other.start
	t.Cleanup(func() {
		if err := primary.ConnectorParts.Close(primary.Connector, link); err != nil {
			t.Error(err)
		}
	})
	connectorEndpoints.Store(primary, endpoint)
	t.Cleanup(func() { connectorEndpoints.Delete(primary) })
	connectorEndpoints.Store(local, other.endpoint)
	t.Cleanup(func() { connectorEndpoints.Delete(local) })
	endpoint.open(t, primary, "open-primary", f.open("1"))
	input := f.open("1")
	input.RuntimeId = "local"
	if out, err := local.Open(t.Context(), "local-disabled", input); err == nil || out != nil || other.endpoint.methods != nil {
		t.Fatal("default choice opened the slot", err)
	}
	if total, revoked := f.participants(t); total != 1 || revoked != 0 {
		t.Fatal("disabled choice touched membership", total, revoked)
	}
	choice.grant.Generation++
	choice.grant.Enabled = true
	choice.grant.Folders = []claude.Folder{{
		WorkspaceID: localFolder,
		Access:      access,
	}}
	choice.grant.Commands = commands
	other.endpoint.open(t, local, "open-local", input)
	if _, visible := other.endpoint.methods["computer.claude.observe"]; visible {
		t.Fatal("owner observation leaked onto local socket")
	}
	if _, visible := other.endpoint.methods["computer.connector.verification"]; visible {
		t.Fatal("the local connection could change desktop verification")
	}
	if _, visible := endpoint.methods["computer.claude.observe"]; visible {
		t.Fatal("owner observation leaked onto primary socket")
	}

	return &pairedSlots{
		participantConnectorFixture: f,
		primary:                     primary,
		local:                       local,
		choice:                      choice,
		child:                       child,
	}
}

func checkSlotAccess(t *testing.T, s *computerConnector, kind authority.Capability, id, path string, allowed bool) {
	t.Helper()
	route := connectorSlotHandle(t, s).Attachment().Route
	lease, err := route.Admit(t.Context(), kind)
	if err == nil {
		err = lease.WithSnapshot(t.Context(), repoport.WithSnapshotParams{
			ParticipantID: lease.Binding().ParticipantID,
			Inspect: func(snapshot authority.Snapshot) error {
				return authority.AuthorizeComputer(*snapshot.Participant, *snapshot.Approval, authority.Action{
					Identity: lease.Binding().Identity,
					Operation: authority.Operation{
						Kind:        kind,
						WorkspaceID: id,
						Path:        path,
					},
				}, s.Clock.Now())
			},
		})
	}
	if (err == nil) != allowed {
		t.Fatalf("%s %s allowed=%v, got %v", kind, id, allowed, err)
	}
}

func TestClaudeSlotNarrowsFullApproval(t *testing.T) {
	for _, access := range []authority.Access{authority.ReadAccess, authority.WriteAccess} {
		t.Run(string(access), func(t *testing.T) {
			pair := openPair(t, access, authority.WorkspaceCommands)
			local := pair.local
			port := local.SlotPort(connectorSlotHandle(t, local))
			approval := port.Sealed()
			if !pair.primary.SlotPort(connectorSlotHandle(t, pair.primary)).Sealed().FullShell() ||
				approval.Commands != authority.WorkspaceCommands || port.Commands() != authority.WorkspaceCommands ||
				approval.Network != authority.NoNetwork || len(approval.Workspaces) != 1 || approval.Workspaces[0].GitHistoryApproved ||
				slices.Contains(approval.Capabilities, authority.Verify) || slices.Contains(approval.Capabilities, authority.NetworkUse) {
				t.Fatal("wrong execution ceiling", approval)
			}
			for _, kind := range []authority.Capability{authority.Read, authority.Write} {
				checkSlotAccess(t, pair.primary, kind, "work", "/disposable/file", true)
				checkSlotAccess(t, pair.primary, kind, localFolder, "/selected/file", true)
				checkSlotAccess(t, local, kind, "work", "/disposable/file", false)
				checkSlotAccess(t, local, kind, localFolder, "/selected/file", kind == authority.Read || access == authority.WriteAccess)
			}
			request := processWireStart(t, local)
			request.WorkspaceId = new(localFolder)
			pair.child.selection = shellDouble(func(context.Context, capabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
				return nil, nil, errors.New("fixture refuses before native preparation")
			})
			outcome := connectorMutationInvoke(t, local, "computer.process.start", "restricted", request)
			if outcome.Status == "ok" || len(pair.child.requests) != 1 || pair.child.requests[0].WorkspaceID != localFolder || pair.child.requests[0].Client != identity.ClaudeLocal {
				t.Fatal("expected only the restricted producer to see the request", outcome, len(pair.child.requests))
			}
		})
	}
}

func TestClaudeSlotRenewalAndWithdrawal(t *testing.T) {
	pair := openPair(t, authority.ReadAccess, authority.NoCommands)
	primary, local := pair.primary, pair.local
	original := connectorSlotHandle(t, primary)
	narrowed := connectorSlotHandle(t, local)
	for i, slot := range []*computerConnector{local, primary} {
		pair.clock.now = pair.clock.Now().Add(12 * time.Hour)
		if err := slot.Renew(t.Context(), connectorSlotHandle(t, slot).Attachment()); err != nil || primary.root.known().RefreshCount != uint64(i+1) {
			t.Fatal("renewal", i, err, primary.root.known().RefreshCount)
		}
		checkSlotAccess(t, primary, authority.Read, "work", "/disposable/file", true)
		checkSlotAccess(t, local, authority.Read, localFolder, "/selected/file", true)
	}
	if local.SlotPort(narrowed).Commands() != authority.NoCommands {
		t.Fatal("disabled commands received a shell")
	}
	if _, err := narrowed.Attachment().Route.Admit(t.Context(), authority.Shell); err == nil {
		t.Fatal("disabled commands admitted a shell lease")
	}
	child := pair.child.connectorProcessNativeDouble
	// Use a synthetic child for ChatGPT's Full command. The registered Full producer would launch a native shell.
	start := processsvc.For(primary.Runs(), primary.SlotPort(original), shellDouble(pair.child.selectShell)).ForStart(func(ctx context.Context) error { return primary.Confirm(original)(ctx, original.Execution()) })
	_, err := start.StartProcess(t.Context(), processsvc.StartProcessCommand{
		OperationID: "job",
		CallID:      "start",
		Full:        true,
		Input: process.ShellInput{
			Command:     "synthetic command",
			RelativeCwd: "/disposable",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	done := processCollectionDone(primary, "job")
	defer func() {
		close(child.completed)
		awaitProcessCollectionDone(t, done)
	}()
	if err := local.Commands().Withdraw(t.Context(), identity.ClaudeLocal); err != nil {
		t.Fatal(err)
	}
	pair.choice.grant.Generation++
	pair.choice.grant.Enabled = false
	if _, err := narrowed.Attachment().Route.Admit(t.Context(), authority.Read); err == nil {
		t.Fatal("previous read survived a disabled choice")
	}
	if err := local.Service.Settle(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if total, revoked := pair.participants(t); total != 2 || revoked != 1 {
		t.Fatal(total, revoked)
	}
	if connectorSlotHandle(t, primary) != original || primary.root.receipt() != pair.receipt || primary.Commands() != local.Commands() {
		t.Fatal("lost the original publication, ChatGPT slot or command owner")
	}
	checkSlotAccess(t, primary, authority.Write, "work", "/disposable/file", true)
	select {
	case <-done:
		t.Fatal("Claude's withdrawal ended ChatGPT's command")
	default:
	}
}

func TestClaudeSlotConcurrentClose(t *testing.T) {
	pair := openPair(t, authority.ReadAccess, authority.NoCommands)
	start := make(chan struct{})
	results := make(chan error, 2)
	for id, s := range map[string]*computerConnector{
		"primary": pair.primary,
		"local":   pair.local,
	} {
		reason := "owner_stop"
		request := wire.ComputerConnectorClose{
			Binding: connectorEndpointOf(t, s).current(t).Endpoint.Binding,
			Reason:  &reason,
		}
		go func() {
			<-start
			_, err := s.Close(t.Context(), "stop-"+id, request)
			results <- err
		}()
	}
	close(start)
	if err := errors.Join(<-results, <-results); err != nil {
		t.Fatal(err)
	}
	if total, revoked := pair.participants(t); total != 2 || revoked != 2 {
		t.Fatal(total, revoked)
	}
}

func TestClaudeShellAdmissionLosesFolderProof(t *testing.T) {
	pair := openPair(t, authority.ReadAccess, authority.WorkspaceCommands)
	local := connectorSlotHandle(t, pair.local).Attachment().Route
	if _, err := local.Admit(t.Context(), authority.Shell); err != nil {
		t.Fatal(err)
	}
	pair.choice.invalidated = true
	if _, err := local.Admit(t.Context(), authority.Shell); err == nil {
		t.Fatal("a restricted command reused withdrawn evidence")
	}
	primary := connectorSlotHandle(t, pair.primary).Attachment().Route
	if _, err := primary.Admit(t.Context(), authority.Shell); err != nil {
		t.Fatal("owner shell changed", err)
	}
}
