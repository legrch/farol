package container

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerclient "github.com/legrch/farol/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	processct "github.com/legrch/farol/modules/computer/contracts/process"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

// The process family's former boot methods, rebuilt over the app operations
// so these tests keep driving them by their old names.
type connectorProcessSelection = processsvc.Selection

func (s *computerConnector) startProcess(ctx context.Context, slot *connectordesktop.Slot, operation, call string, selectLaunch connectorProcessSelection) (*processct.StartResponse, error) {
	return s.startProcessWithAudit(ctx, slot, operation, call, selectLaunch, processsvc.AuditCommand{})
}

func (s *computerConnector) startProcessWithAudit(ctx context.Context, slot *connectordesktop.Slot, operation, call string, selectLaunch connectorProcessSelection, command processsvc.AuditCommand) (*processct.StartResponse, error) {
	var selected processsvc.Selection
	if selectLaunch != nil {
		selected = func(ctx context.Context, lease processsvc.Execution) (processsvc.Prepared, processsvc.ObservationWorkspace, error) {
			prepared, workspace, err := selectLaunch(ctx, lease)
			return prepared, workspace, processct.ServiceFailure(err)
		}
	}
	return processct.ConnectorStart(s.ProcessConnector().Start(ctx, processsvc.StartCommand{Slot: s.SlotPort(slot), OperationID: operation, CallID: call, Select: selected, Audit: command}))
}

// Real connector/host guard/execution issuer/process owners. Persistence,
// physical workspace and child are explicit in-memory doubles. The positive
// fixture selects a Shell ceiling directly; Open without a producer strips it.
// No child, filesystem, socket, provider, native qualification or MCP is used.
type connectorProcessJournalDouble struct {
	*chatMutationJournal
	scope       processsvc.ConnectorReservationScope
	intent      processsvc.Intent
	selections  int
	reserves    int
	reserveFail bool
	// recorded answers as a journal that held the operation before this
	// lifetime: with the stored record, or, after a restart changed the call,
	// generation and deadline, with a refusal that keeps none.
	recorded, rebound bool
}

// storedProcessJournalDouble is a journal that also reads stored results, and
// holds none. It counts the lookups.
type storedProcessJournalDouble struct {
	*connectorProcessJournalDouble
	lookups int
}

func (j *storedProcessJournalDouble) LoadProcessTerminal(context.Context, mutation.Identity) (*processsvc.TerminalResult, error) {
	j.lookups++
	return nil, nil
}

func (j *connectorProcessJournalDouble) ConnectorProcessReservation(scope processsvc.ConnectorReservationScope) (processsvc.Reservation, error) {
	j.selections++
	j.scope = scope
	return j, nil
}

func (j *connectorProcessJournalDouble) Reserve(_ context.Context, intent processsvc.Intent) (*processsvc.ReservationReceipt, error) {
	j.reserves++
	j.intent = intent
	if j.reserveFail {
		return nil, errors.New("controlled lost reservation ACK")
	}
	if j.rebound {
		return nil, errors.Join(errors.New("controlled binding mismatch"), computerrepo.ErrOperationRecorded)
	}
	if j.recorded {
		return &processsvc.ReservationReceipt{Status: processsvc.Existing, Intent: intent}, nil
	}
	return &processsvc.ReservationReceipt{Status: processsvc.Reserved, Intent: intent}, nil
}

type connectorProcessNativeDouble struct {
	s             *computerConnector
	journal       *connectorProcessJournalDouble
	seal          processsvc.Seal
	selects       int
	spawns        int
	reads         int
	probes        int
	beforeSpawn   func()
	afterSpawn    func()
	afterRead     func()
	afterProbe    func()
	readErr       error
	terminal      bool
	terminalCode  *int
	supervisor    processsvc.SupervisorState
	groupGone     bool
	completed     chan struct{}
	completionErr error
	// waiting closes when the child's collector starts to wait for it.
	waiting     chan struct{}
	waitingOnce sync.Once
	stdoutData  []byte
	stderrData  []byte
	// paged, when set, is the whole Read: a child that answers in windows and
	// may be read while the root is busy.
	paged func(processsvc.Window) (*processsvc.Observation, error)
}

func (n *connectorProcessNativeDouble) WaitForCompletion(ctx context.Context) error {
	n.waitingOnce.Do(func() { close(n.waiting) })
	select {
	case <-n.completed:
		return n.completionErr
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (n *connectorProcessNativeDouble) selectLaunch(_ context.Context, lease processsvc.Execution) (processsvc.Prepared, processsvc.ObservationWorkspace, error) {
	n.selects++
	if lease == nil {
		return nil, nil, errors.New("missing original lease")
	}
	return n, n, nil
}

func (n *connectorProcessNativeDouble) Seal() processsvc.Seal { return n.seal }

func (n *connectorProcessNativeDouble) Handle() string { return "retained-child" }

func (n *connectorProcessNativeDouble) Spawn(ctx context.Context, request processsvc.SpawnRequest) (processsvc.Child, error) {
	if n.journal.reserves != 1 || !request.Deadline.Equal(n.journal.intent.Deadline) {
		return nil, &processsvc.NativeFailure{Unknown: true}
	}
	if n.beforeSpawn != nil {
		n.beforeSpawn()
	}
	if err := request.Check(ctx); err != nil {
		return nil, &processsvc.NativeFailure{}
	}
	n.spawns++
	if n.afterSpawn != nil {
		n.afterSpawn()
	}
	return n, nil
}

func (n *connectorProcessNativeDouble) unlocked() bool {
	if !n.s.mutations().fixture().TryLock() {
		return false
	}
	n.s.mutations().fixture().Gate().Unlock()
	return connectorGuardFree(n.s)
}

func (n *connectorProcessNativeDouble) ObserveWorkspace(context.Context) (*processsvc.ObservedWorkspace, error) {
	// A paging child is read while the root is busy, so a taken gate says
	// nothing about who took it.
	if n.paged == nil && !n.unlocked() {
		return nil, errors.New("probe under owner lock")
	}
	n.probes++
	if n.afterProbe != nil {
		n.afterProbe()
	}
	return &processsvc.ObservedWorkspace{WorkspaceID: n.seal.WorkspaceID, Root: n.seal.Root, RootIdentity: n.seal.RootIdentity}, nil
}

func (n *connectorProcessNativeDouble) Read(_ context.Context, window processsvc.Window) (*processsvc.Observation, error) {
	if n.paged != nil {
		return n.paged(window)
	}
	if !n.unlocked() {
		return nil, errors.New("read under owner lock")
	}
	n.reads++
	if n.afterRead != nil {
		n.afterRead()
	}
	if n.readErr != nil {
		return nil, n.readErr
	}
	stdout, stderr := n.stdoutData, n.stderrData
	if stdout == nil {
		stdout = []byte("saved")
	}
	if stderr == nil {
		stderr = []byte("err")
	}
	out := &processsvc.Observation{Handle: n.Handle(), Root: processsvc.RootRunning, GroupCleanup: processsvc.CleanupPending, DescendantCleanup: processsvc.CleanupPending,
		Stdout: stdout, Stderr: stderr, StdoutOffset: window.StdoutOffset, StderrOffset: window.StderrOffset,
		StdoutNext: window.StdoutOffset + uint64(len(stdout)), StderrNext: window.StderrOffset + uint64(len(stderr)), StdoutBytes: window.StdoutOffset + uint64(len(stdout)), StderrBytes: window.StderrOffset + uint64(len(stderr))}
	if n.terminal {
		code := 7
		if n.terminalCode != nil {
			code = *n.terminalCode
		}
		out.Root, out.Waited, out.ExitCode = processsvc.RootExited, true, &code
		out.GroupCleanup, out.DescendantCleanup, out.OutputDrained = processsvc.CleanupConfirmed, processsvc.CleanupConfirmed, true
	}
	if n.supervisor != "" {
		out.Supervisor = n.supervisor
		out.GroupCleanup, out.DescendantCleanup = processsvc.CleanupUnverified, processsvc.CleanupUnverified
		if n.groupGone {
			out.GroupCleanup = processsvc.CleanupConfirmed
		}
	}
	return out, nil
}

func (n *connectorProcessNativeDouble) Cancel(context.Context) (*processsvc.CancelReceipt, error) {
	return nil, errors.New("observation must never cancel")
}

func connectorProcessFixture(t *testing.T, stored ...*storedProcessJournalDouble) (*computerConnector, *connectorJournalFixture, *connectorProcessJournalDouble, *connectorProcessNativeDouble, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, _, _, input := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Shell}
	access.approval.Commands = authority.WorkspaceCommands
	access.approval.Workspaces[0].ShellVerified = true
	access.PutApproval(access.approval)
	s.root.known().Approval = access.approval.Clone()
	deps, journal, _ := chatMutationDependencies()
	j := &connectorProcessJournalDouble{chatMutationJournal: journal}
	deps.Repository = j
	for _, journal := range stored {
		journal.connectorProcessJournalDouble = j
		deps.Repository = journal
	}
	var err error
	s.root.mutations, err = settingsMutations(s.root, deps)
	if err != nil {
		t.Fatal(err)
	}
	n := &connectorProcessNativeDouble{s: s, journal: j, completed: make(chan struct{}), waiting: make(chan struct{}), seal: processsvc.Seal{Digest: strings.Repeat("a", 64), WorkspaceID: "work", Root: "/disposable", Cwd: "/disposable", RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}
	t.Cleanup(func() {
		s.Cancel()
		s.mutations().fixture().Gate().Lock()
		var waits []<-chan struct{}
		for _, operation := range s.mutations().fixture().Records() {
			if operation.Process != nil && processsvc.Inspect(operation.Process).CollectionDone != nil {
				waits = append(waits, processsvc.Inspect(operation.Process).CollectionDone)
			}
		}
		s.mutations().fixture().Gate().Unlock()
		for _, done := range waits {
			select {
			case <-done:
			case <-time.After(time.Second):
				t.Error("controlled completion waiter did not close")
			}
		}
	})
	selectConnectorProcessSlot(t, s, access, input, "original")
	return s, access, j, n, input
}

// selectConnectorProcessSlot replaces the connector's slot with a real Open
// of input that composes the process owner: the current slot, if any, is
// closed first. The suffix names the Open.
func selectConnectorProcessSlot(t *testing.T, s *computerConnector, access *connectorJournalFixture, input wire.ComputerConnectorOpen, suffix string) {
	t.Helper()
	e := connectorEndpointOf(t, s)
	if e.live {
		connectorClose(t, s)
	}
	if s.root.processes == nil {
		// The family tests select their launch themselves; Open needs only a
		// process composition to bind the process routes.
		s.root.processes = func(context.Context, processsvc.Execution, connectorShellRequest) (processsvc.Prepared, processsvc.ObservationWorkspace, error) {
			return nil, nil, errors.New("the process fixture selects through the family function")
		}
	}
	access.PutApproval(access.approval)
	connectorOpen(t, s, "open-"+suffix, input)
}

// ledgerProbeGate is the root's claim gate with a witness: each claim first
// reports whether the operation ledger's gate was free when the claim began.
type ledgerProbeGate struct {
	root   *sync.Mutex
	ledger *SettingsMutationIngress
	free   []bool // guarded by root
}

func (g *ledgerProbeGate) Lock() {
	free := g.ledger.fixture().TryLock()
	if free {
		g.ledger.fixture().Gate().Unlock()
	}
	g.root.Lock()
	g.free = append(g.free, free)
}

func (g *ledgerProbeGate) Unlock() { g.root.Unlock() }

// connectorShellRequest is the shell input the composed tests select with.
type connectorShellRequest = computerclient.ShellInput
