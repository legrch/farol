package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/process"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/computerfixture"
)

// The process family's former boot methods, rebuilt over the app operations
// so these tests keep driving them by their old names.
type connectorProcessSelection = func(context.Context, capabilityport.Execution) (clientport.Prepared, clientport.ObservationWorkspace, error)

// Keep the admitted execution fixed while the fixture changes its witnesses.
type connectorProcessObservation struct {
	capabilityport.Slot
	lease capabilityport.Execution
}

func (o *connectorProcessObservation) Admit(ctx context.Context, kind authority.Capability) (capabilityport.Execution, error) {
	if kind != authority.Read || ctx.Err() != nil {
		return nil, errors.New("expected a live read")
	}
	return o.lease, nil
}

// connectorProcessRefusal is a settled process refusal of code.
func connectorProcessRefusal(code string) error {
	return &domain.ProcessFailure{Code: code}
}

func connectorProcessUnknown() error {
	return &domain.ProcessFailure{
		Code:    "PROCESS_OUTCOME_UNKNOWN",
		Unknown: true,
	}
}

// startedProcess is one started command: the operation the test named and the
// handle the start answered.
type startedProcess struct {
	OperationID string
	Handle      string
}

func (s *computerConnector) startProcess(ctx context.Context, slot *connectorSlot, operation, call string, selectLaunch connectorProcessSelection) (*startedProcess, error) {
	return s.startProcessWithAudit(ctx, slot, operation, call, selectLaunch, "")
}

func (s *computerConnector) startProcessWithAudit(ctx context.Context, slot *connectorSlot, operation, call string, selectLaunch connectorProcessSelection, running string) (*startedProcess, error) {
	var selected capabilityport.ShellSelector
	if selectLaunch != nil {
		selected = shellDouble(func(ctx context.Context, lease capabilityport.Execution, _ process.ShellInput) (clientport.Prepared, clientport.ObservationWorkspace, error) {
			return selectLaunch(ctx, lease)
		})
	}
	start := processsvc.For(s.Runs(), s.SlotPort(slot), selected).ForStart(func(context.Context) error { return nil })
	out, err := start.StartProcess(ctx, processsvc.StartProcessCommand{
		OperationID: operation,
		CallID:      call,
		Input: process.ShellInput{
			WorkspaceID: "work",
			RelativeCwd: ".",
			Command:     running,
		},
	})
	if err != nil {
		return nil, err
	}
	return &startedProcess{
		OperationID: operation,
		Handle:      out.Handle,
	}, nil
}

// processEnd is how one process ended, as the operations log asks for it.
func (s *computerConnector) processEnd(ctx context.Context, operation, build, runtime string) (audit.Fact, bool) {
	end := s.Commands().ProcessEnd(ctx, audit.Reference{
		OperationID: operation,
		BuildID:     build,
		RuntimeID:   runtime,
	})
	if end == nil {
		return audit.Fact{}, false
	}
	return *end, true
}

// detailsUnavailable reports an end whose details say that no excerpt could be
// filtered.
func detailsUnavailable(end audit.Fact) bool {
	if end.Damaged || end.Details == nil {
		return false
	}
	for _, value := range []audit.Excerpt{end.Details.Command, end.Details.Stdout, end.Details.Stderr} {
		if value.State != "unavailable" || value.Reason == nil || *value.Reason != "filter_unavailable" || value.Text != nil {
			return false
		}
	}
	return true
}

func (s *computerConnector) processObservation(ctx context.Context, slot *connectorSlot) (*connectorProcessObservation, error) {
	route := s.SlotPort(slot)
	out, err := route.Admit(ctx, authority.Read)
	if err != nil {
		return nil, err
	}
	return &connectorProcessObservation{
		Slot:  route,
		lease: out,
	}, nil
}

func (s *computerConnector) observeStoredProcess(ctx context.Context, selected *connectorProcessObservation, operation string, request processWindow,
	selectWorkspace func(process.Seal) (clientport.ObservationWorkspace, error)) (*process.Reading, error) {
	observing := *s.Connector
	observing.Observe = computerfixture.Observe(selectWorkspace)
	on := processsvc.For(observing.Runs(), selected, nil)
	out, err := on.ReadProcess(ctx, request.query(operation))
	if err != nil {
		return nil, err
	}
	return out.Reading, nil
}

// processWindow names one window of one child's output.
type processWindow struct {
	Tail         bool
	Handle       string
	StdoutOffset uint64
	StderrOffset uint64
}

func (w processWindow) query(operation string) processsvc.ReadProcessQuery {
	return processsvc.ReadProcessQuery{
		OperationID: operation,
		Handle:      w.Handle,
		Window: process.Window{
			Tail:         w.Tail,
			StdoutOffset: w.StdoutOffset,
			StderrOffset: w.StderrOffset,
		},
	}
}

func processReadWire(slot *connectorSlot, in wire.ComputerConnectorProcessRead, out *process.Reading) (*wire.ComputerConnectorProcessResult, error) {
	if slot == nil {
		return nil, connectorProcessUnknown()
	}
	var request computerv1.ConnectorProcessRead
	data, err := json.Marshal(in)
	if err == nil {
		err = protojson.Unmarshal(data, &request)
	}
	if err != nil {
		return nil, err
	}
	result, err := processrpc.ProcessResult(slot.Execution(), &request, out)
	if err != nil {
		return nil, err
	}
	var spelled wire.ComputerConnectorProcessResult
	if data, err = (protojson.MarshalOptions{EmitDefaultValues: true}).Marshal(result); err == nil {
		err = json.Unmarshal(data, &spelled)
	}
	return &spelled, err
}

// Real connector/host guard/execution issuer/process owners. Persistence,
// physical workspace and child are explicit in-memory doubles. The positive
// fixture selects a Shell ceiling directly; Open without a producer strips it.
// No child, filesystem, socket, provider, native qualification or MCP is used.
type connectorProcessJournalDouble struct {
	*chatMutationJournal
	scope       process.ConnectorScope
	intent      process.Intent
	selections  int
	reserves    int
	reserveFail bool
	// recorded answers as a journal that held the operation before this
	// lifetime: with the stored record, or, after a restart changed the call,
	// generation and deadline, with a refusal that keeps none.
	recorded bool
	rebound  bool
}

// storedProcessJournalDouble holds no stored result and counts the lookups.
type storedProcessJournalDouble struct {
	*connectorProcessJournalDouble
	lookups int
}

func (j *storedProcessJournalDouble) LoadProcessTerminal(context.Context, repoport.LoadProcessTerminalParams) (*process.Completion, error) {
	j.lookups++
	return nil, nil
}

func (j *connectorProcessJournalDouble) ConnectorProcessReservation(scope process.ConnectorScope) (repoport.ProcessReservation, error) {
	j.selections++
	j.scope = scope
	return j, nil
}

func (j *connectorProcessJournalDouble) ReserveProcess(_ context.Context, intent process.Intent) (*repoport.ProcessReceipt, error) {
	j.reserves++
	j.intent = intent
	if j.reserveFail {
		return nil, errors.New("controlled lost reservation ACK")
	}
	if j.rebound {
		return nil, errors.Join(errors.New("controlled binding mismatch"), repoport.ErrOperationRecorded)
	}
	if j.recorded {
		return &repoport.ProcessReceipt{
			Status: repoport.Existing,
			Intent: intent,
		}, nil
	}
	return &repoport.ProcessReceipt{
		Status: repoport.Reserved,
		Intent: intent,
	}, nil
}

type connectorProcessNativeDouble struct {
	s             *computerConnector
	journal       *connectorProcessJournalDouble
	seal          process.Seal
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
	supervisor    process.SupervisorState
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
	paged func(process.Window) (*process.Observation, error)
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

func (n *connectorProcessNativeDouble) selectLaunch(_ context.Context, lease capabilityport.Execution) (clientport.Prepared, clientport.ObservationWorkspace, error) {
	n.selects++
	if lease == nil {
		return nil, nil, errors.New("missing original lease")
	}
	return n, n, nil
}

func (n *connectorProcessNativeDouble) Seal() process.Seal { return n.seal }

func (n *connectorProcessNativeDouble) Handle() string { return "retained-child" }

func (n *connectorProcessNativeDouble) Spawn(ctx context.Context, request clientport.Spawn) (clientport.Child, error) {
	if n.journal.reserves != 1 || !request.Deadline.Equal(n.journal.intent.Deadline) {
		return nil, &domain.NativeFailure{Unknown: true}
	}
	if n.beforeSpawn != nil {
		n.beforeSpawn()
	}
	if err := request.Check(ctx); err != nil {
		return nil, &domain.NativeFailure{}
	}
	n.spawns++
	if n.afterSpawn != nil {
		n.afterSpawn()
	}
	return n, nil
}

// ledgerGateFree reports whether the caller runs outside the ledger gate. A
// release holds it for a moment on its own goroutine, so a taken gate is waited
// for: one that the caller itself holds never comes free.
func ledgerGateFree(s *computerConnector) bool {
	return ledgerFree(s.mutations())
}

func (n *connectorProcessNativeDouble) unlocked() bool {
	return ledgerGateFree(n.s) && connectorGuardFree(n.s)
}

func (n *connectorProcessNativeDouble) ObserveWorkspace(context.Context) (*clientport.ObservedWorkspace, error) {
	// A paging child is read while the root is busy, so a taken gate says
	// nothing about who took it.
	if n.paged == nil && !n.unlocked() {
		return nil, errors.New("probe under owner lock")
	}
	n.probes++
	if n.afterProbe != nil {
		n.afterProbe()
	}
	return &clientport.ObservedWorkspace{
		WorkspaceID:  n.seal.WorkspaceID,
		Root:         n.seal.Root,
		RootIdentity: n.seal.RootIdentity,
	}, nil
}

func (n *connectorProcessNativeDouble) Read(_ context.Context, window process.Window) (*process.Observation, error) {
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
	out := &process.Observation{
		Handle:            n.Handle(),
		Root:              process.RootRunning,
		GroupCleanup:      process.CleanupPending,
		DescendantCleanup: process.CleanupPending,
		Stdout:            stdout,
		Stderr:            stderr,
		StdoutOffset:      window.StdoutOffset,
		StderrOffset:      window.StderrOffset,
		StdoutNext:        window.StdoutOffset + uint64(len(stdout)),
		StderrNext:        window.StderrOffset + uint64(len(stderr)),
		StdoutBytes:       window.StdoutOffset + uint64(len(stdout)),
		StderrBytes:       window.StderrOffset + uint64(len(stderr)),
	}
	if n.terminal {
		code := 7
		if n.terminalCode != nil {
			code = *n.terminalCode
		}
		out.Root, out.Waited, out.ExitCode = process.RootExited, true, &code
		out.GroupCleanup, out.DescendantCleanup, out.OutputDrained = process.CleanupConfirmed, process.CleanupConfirmed, true
	}
	if n.supervisor != "" {
		out.Supervisor = n.supervisor
		out.GroupCleanup, out.DescendantCleanup = process.CleanupUnverified, process.CleanupUnverified
		if n.groupGone {
			out.GroupCleanup = process.CleanupConfirmed
		}
	}
	return out, nil
}

func (n *connectorProcessNativeDouble) Cancel(context.Context) (*clientport.CancelReceipt, error) {
	return nil, errors.New("observation must never cancel")
}

func connectorProcessFixture(t *testing.T, stored ...*storedProcessJournalDouble) (*computerConnector, *connectorJournalFixture, *connectorProcessJournalDouble, *connectorProcessNativeDouble, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, _, _, input := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Shell}
	access.approval.Commands = authority.WorkspaceCommands
	access.approval.Workspaces[0].ShellVerified = true
	access.PutApproval(access.approval)
	input.Publication = s.root.approve(access.approval)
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
	n := &connectorProcessNativeDouble{
		s:         s,
		journal:   j,
		completed: make(chan struct{}),
		waiting:   make(chan struct{}),
		seal: process.Seal{
			Digest:      strings.Repeat("a", 64),
			WorkspaceID: "work",
			Root:        "/disposable",
			Cwd:         "/disposable",
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		},
	}
	t.Cleanup(func() {
		s.endBackend()
		var waits []<-chan struct{}
		heldLedger(s.mutations(), func(held repoport.LedgerHeld[*commandcap.Attempt]) {
			for _, attempt := range held.Attempts() {
				if attempt.CollectionDone() != nil {
					waits = append(waits, attempt.CollectionDone())
				}
			}
		})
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
		s.root.processes = shellDouble(func(context.Context, capabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
			return nil, nil, errors.New("the process fixture selects through the family function")
		})
	}
	access.PutApproval(access.approval)
	connectorOpen(t, s, "open-"+suffix, input)
}

func startConnectorProcessFixture(t *testing.T, s *computerConnector, n *connectorProcessNativeDouble) *startedProcess {
	t.Helper()
	out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", "process-call", n.selectLaunch)
	if err != nil || out == nil || out.Handle != n.Handle() {
		t.Fatal(out, err)
	}
	// The child's collector runs on its own goroutine and takes the owner lock
	// when its wait ends, which the probes of this double refuse to meet. A
	// collector that had yet to run would end its wait at once after the test
	// made the outcome unknown, so the test goes on only once it waits.
	select {
	case <-n.waiting:
	case <-time.After(10 * time.Second):
		t.Fatal("the child's collector did not start to wait")
	}
	return out
}

func TestConnectorProcessRootReconnectKeepsOneOriginal(t *testing.T) {
	s, access, journal, native, input := connectorProcessFixture(t)
	firstSlot := connectorSlotHandle(t, s)
	start := startConnectorProcessFixture(t, s, native)
	original, scope := journal.intent, journal.scope
	if original.Binding.SessionID != connectorEndpointOf(t, s).current(t).Execution.SessionId || scope.Host != firstSlot.Host() || scope.CallID != "process-call" || scope.Generation != 1 || scope.ComputerGeneration != 3 || journal.reserves != 1 || native.spawns != 1 {
		t.Fatal("wrong original selection", original, scope)
	}
	if out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", "another-call", native.selectLaunch); out != nil || err == nil || native.selects != 1 {
		t.Fatal("duplicate selected a replacement")
	}
	access.clock.now = access.clock.now.Add(16 * time.Second)
	input.RuntimeId = "new-runtime"
	selectConnectorProcessSlot(t, s, access, input, "reconnected")
	native.terminal = true
	out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle})
	if err != nil || out == nil || out.State != process.Terminal || string(out.Observation.Stdout) != "saved" || string(out.Observation.Stderr) != "err" || out.Observation.ExitCode == nil || *out.Observation.ExitCode != 7 {
		t.Fatal("retained observation refused", out, err)
	}
	if journal.intent != original || journal.scope != scope || journal.selections != 1 || journal.reserves != 1 || native.selects != 1 || native.spawns != 1 || native.probes != 2 {
		t.Fatal("reconnect renewed intent or repeated an effect")
	}
	if out, err := s.observeProcess(context.Background(), firstSlot, start.OperationID, processWindow{Handle: start.Handle}); out != nil || err == nil {
		t.Fatal("old slot disclosed")
	}
	if s.mutations().freezeForRetirement() == nil {
		t.Fatal("memory terminal became durable retirement proof")
	}
	if ledgerSize(s.mutations()) != 1 || journal.loads != 0 || journal.saves != 0 {
		t.Fatal("second registry or cold result lookup")
	}
}

func TestConnectorProcessRootFailsClosedAcrossCurrentBoundaries(t *testing.T) {
	for _, fault := range []string{"withdraw-before", "withdraw-probe", "withdraw-child", "unknown-before", "unknown-child", "publication", "generation", "foreign-profile", "changed-root", "wrong-handle", "no-record", "file-record"} {
		t.Run(fault, func(t *testing.T) {
			s, access, journal, native, _ := connectorProcessFixture(t)
			start := startConnectorProcessFixture(t, s, native)
			withdraw := connectorSlotHandle(t, s).Attachment().Guard.Close
			switch fault {
			case "withdraw-before":
				withdraw()
			case "withdraw-probe":
				native.afterProbe = withdraw
			case "withdraw-child":
				native.afterRead = withdraw
			case "unknown-before":
				s.root.rootState().Cross()
			case "unknown-child":
				native.afterRead = func() { s.root.rootState().Cross() }
			case "publication":
				s.root.republish(func(p *wire.ComputerAuthorityPublication, _ *authority.Approval) { p.SettingsRevision = "99" })
			case "generation":
				access.approval.Generation++
				access.PutApproval(access.approval)
			case "foreign-profile":
				s.root.peer.ProfileId = "other"
			case "changed-root":
				native.seal.RootIdentity.Inode = "9"
			case "wrong-handle":
				start.Handle = "other-child"
			case "no-record":
				start.OperationID = "absent"
			case "file-record":
				endAttempt(writesLedger(s.mutations()), "file", new(writecap.Attempt), settled)
				start.OperationID = "file"
			}
			out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle})
			if out != nil || err == nil || native.spawns != 1 || journal.reserves != 1 || journal.loads != 0 {
				t.Fatal("current boundary disclosed or re-executed", out, err)
			}
			if fault != "withdraw-child" && fault != "unknown-child" && native.reads != 0 {
				t.Fatal("invalid current state reached child IO")
			}
		})
	}
}

func TestConnectorProcessRootUnknownAndMutationOwnersStaySeparate(t *testing.T) {
	s, _, journal, native, _ := connectorProcessFixture(t)
	start := startConnectorProcessFixture(t, s, native)
	native.readErr = &domain.NativeFailure{Unknown: true}
	if out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle}); out != nil || err == nil {
		t.Fatal("unknown child became success")
	}
	native.readErr, native.terminal = nil, true
	out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), start.OperationID, processWindow{Handle: start.Handle})
	if err != nil {
		var failure *domain.ProcessFailure
		if out != nil || !errors.As(err, &failure) || failure.Code != "PROCESS_OUTCOME_UNKNOWN" || !failure.Unknown {
			t.Fatal("unexpected unknown outcome", out, err)
		}
	} else if out == nil || out.State != process.Unknown {
		t.Fatal("unknown was cleared", out, err)
	}
	if out, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), start.OperationID, mutationsvc.ConnectorObservation{
		WorkspaceID:  "work",
		RelativePath: "note.md",
	}); out != nil || err == nil || journal.loads != 0 {
		t.Fatal("file observer adopted process reservation")
	}
	if s.mutations().freezeForRetirement() == nil || native.spawns != 1 {
		t.Fatal("unknown retired or re-executed")
	}
}

func TestConnectorProcessRootOriginalReservationAndPendingFreeze(t *testing.T) {
	for _, mode := range []string{"lost-reservation", "withdraw-before-spawn", "freeze-during-selection"} {
		t.Run(mode, func(t *testing.T) {
			s, _, journal, native, _ := connectorProcessFixture(t)
			selectLaunch := native.selectLaunch
			switch mode {
			case "lost-reservation":
				journal.reserveFail = true
			case "withdraw-before-spawn":
				native.beforeSpawn = connectorSlotHandle(t, s).Attachment().Guard.Close
			case "freeze-during-selection":
				selectLaunch = func(ctx context.Context, lease capabilityport.Execution) (clientport.Prepared, clientport.ObservationWorkspace, error) {
					if s.mutations().freezeForRetirement() == nil {
						t.Fatal("pending selection retired")
					}
					return native.selectLaunch(ctx, lease)
				}
			}
			out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", "call", selectLaunch)
			if out != nil || err == nil || native.spawns != 0 || s.mutations().freezeForRetirement() == nil {
				t.Fatal("lost/refused boundary executed or retired", out, err)
			}
			if _, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", "another-call", selectLaunch); err == nil || native.selects != 1 {
				t.Fatal("original selection repeated")
			}
		})
	}
}

// An operation ID the journal already holds, from before a restart, starts
// nothing. That attempt leaves nothing of its own to settle: the operation is
// read from its stored result, and the root can still retire.
func TestConnectorProcessRootRecordedOperationStaysObservable(t *testing.T) {
	for _, mode := range []string{"same binding", "after a restart"} {
		t.Run(mode, func(t *testing.T) {
			stored := &storedProcessJournalDouble{}
			s, _, journal, native, _ := connectorProcessFixture(t, stored)
			journal.recorded, journal.rebound = mode == "same binding", mode == "after a restart"
			out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", "call", native.selectLaunch)
			var refused *domain.ProcessFailure
			if out != nil || !errors.As(err, &refused) || !refused.Unknown || native.spawns != 0 {
				t.Fatal("a recorded operation was started again", out, err)
			}
			if disposition, err := s.mutations().Capability.RecoveryDisposition(context.Background(), repoport.RecoveryDispositionParams{
				Client:   identity.ChatGPT,
				Reserved: false,
			}); err != nil || disposition != ledger.SettledLedger {
				t.Fatal("an attempt that started nothing held a new connection", disposition, err)
			}
			read, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", processWindow{Handle: "original-handle"})
			if read != nil || !errors.As(err, &refused) || refused.Code != "PROCESS_RESULT_UNAVAILABLE" || stored.lookups != 1 {
				t.Fatal("the stored result was not looked up", read, err, stored.lookups)
			}
			if err := s.mutations().freezeForRetirement(); err != nil {
				t.Fatal("an attempt that started nothing held retirement", err)
			}
		})
	}
}

// A command and a file edit share one operation ledger. The one the journal
// refused because the other held the ID owns nothing, so it hides no stored
// result.
func TestConnectorRefusedIDHidesNoStoredResult(t *testing.T) {
	t.Run("a command reused the ID of an edit", func(t *testing.T) {
		s, _, journal, native, _ := connectorProcessFixture(t)
		journal.rebound = true
		if out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", "call", native.selectLaunch); out != nil || err == nil {
			t.Fatal("a recorded operation was started again", out, err)
		}
		loads := journal.loads
		_, err := s.observeMutation(context.Background(), connectorSlotHandle(t, s), "process-operation", mutationsvc.ConnectorObservation{
			WorkspaceID:  "work",
			RelativePath: "note.md",
		})
		var classified *domain.AuthorityFailure
		if journal.loads != loads+1 || errors.As(err, &classified) && classified.Code == "COMPUTER_MUTATION_OPERATION_CONFLICT" {
			t.Fatal("the stored edit was not looked up", err, journal.loads-loads)
		}
	})
	t.Run("an edit reused the ID of a command", func(t *testing.T) {
		earlier, _, held, _, _ := connectorMutationFixture(t)
		if _, err := earlier.mutate(context.Background(), connectorSlotHandle(t, earlier), "process-operation", "earlier-call", connectorWriteFixture()); err != nil {
			t.Fatal(err)
		}
		stored := &storedProcessJournalDouble{}
		s, access, journal, _, input := connectorProcessFixture(t, stored)
		access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write, authority.Shell}
		access.approval.Workspaces[0].Access = authority.WriteAccess
		access.PutApproval(access.approval)
		input.Publication = s.root.approve(access.approval)
		selectConnectorProcessSlot(t, s, access, input, "writer")
		maps.Copy(journal.records, held.records)
		if out, err := s.mutate(context.Background(), connectorSlotHandle(t, s), "process-operation", "call", connectorWriteFixture()); out != nil || err == nil {
			t.Fatal("a recorded operation was run again", out, err)
		}
		read, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), "process-operation", processWindow{Handle: "original-handle"})
		var refused *domain.ProcessFailure
		if read != nil || !errors.As(err, &refused) || refused.Code != "PROCESS_RESULT_UNAVAILABLE" || stored.lookups != 1 {
			t.Fatal("the stored command result was not looked up", read, err, stored.lookups)
		}
	})
}

func TestConnectorProcessRootNormalOpenStillRefusesShell(t *testing.T) {
	s, _, journal, native, input := connectorProcessFixture(t)
	connectorClose(t, s)
	s.root.processes = nil // the normal composition has no process owner
	if _, err := s.Open(context.Background(), "normal-open", input); err != nil {
		t.Fatal(err)
	}
	if out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "normal-process", "call", native.selectLaunch); out != nil || err == nil || native.selects != 0 || journal.reserves != 0 {
		t.Fatal("source composition enabled unqualified Shell", out, err)
	}
	if s.mutations().freezeForRetirement() != nil {
		t.Fatal("pure pre-start refusal blocked retirement")
	}
}

// Synthetic messages deliberately carry secret-like content. These cases prove
// the closed code boundary, not any native or live-provider behavior.
func connectorPreparationCases() []struct {
	name    string
	err     error
	code    string
	outcome string
} {
	return []struct {
		name    string
		err     error
		code    string
		outcome string
	}{
		{"policy", fmt.Errorf("synthetic token=fixture-private /private/fixture: %w", connectorProcessRefusal("PROCESS_PREPARATION_POLICY_MISMATCH")), "PROCESS_PREPARATION_POLICY_MISMATCH", "refused"},
		{"workspace", &domain.ProcessFailure{Code: "PROCESS_PREPARATION_WORKSPACE_STALE"}, "PROCESS_PREPARATION_WORKSPACE_STALE", "refused"},
		{"scope", connectorProcessRefusal("PROCESS_PREPARATION_SCOPE_REFUSED"), "PROCESS_PREPARATION_SCOPE_REFUSED", "refused"},
		{"changed-policy", connectorProcessRefusal("PROCESS_PREPARATION_AUTHORIZATION_CHANGED"), "PROCESS_PREPARATION_AUTHORIZATION_CHANGED", "refused"},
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
	}
}

func TestConnectorProcessPreparationPreservesOnlyClosedCodes(t *testing.T) {
	for _, tc := range connectorPreparationCases() {
		t.Run(tc.name, func(t *testing.T) {
			s, _, journal, native, _ := connectorProcessFixture(t)
			selection := func(context.Context, capabilityport.Execution) (clientport.Prepared, clientport.ObservationWorkspace, error) {
				return nil, nil, tc.err
			}
			out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "preparation-operation", "preparation-call", selection)
			var failure *domain.ProcessFailure
			if out != nil || !errors.As(err, &failure) || failure.Code != tc.code || failure.Unknown != (tc.outcome == "outcome_unknown") || err.Error() != tc.code || journal.reserves != 0 || native.spawns != 0 {
				t.Fatal("preparation classification was lost or leaked")
			}
			if out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "preparation-operation", "another-call", selection); out != nil || err == nil {
				t.Fatal("preparation failure permitted replay")
			}
			if tc.name == "native-filesystem" {
				awaitProcessCollection(t, s, "preparation-operation")
				if s.Commands().DrainProcesses(context.Background()) != nil || s.mutations().freezeForRetirement() != nil {
					t.Fatal("known pre-reservation refusal blocked clean retirement")
				}
			}
		})
	}
}

// The process ceiling result is its own: a full ledger refuses a fresh process
// start as a process outcome-unknown, before the operation ID is claimed and
// before reservation, selection or spawn.
func TestConnectorProcessLedgerCeilingIsUnknownBeforeClaim(t *testing.T) {
	s, _, journal, native, _ := connectorProcessFixture(t)
	fillSettledLedger(t, s.mutations(), 4095)
	startConnectorProcessFixture(t, s, native)
	claims, reserves, selects, spawns := operationClaims(s.root), journal.reserves, native.selects, native.spawns
	out, err := s.startProcess(context.Background(), connectorSlotHandle(t, s), "over-ceiling", "over-call", native.selectLaunch)
	var failure *domain.ProcessFailure
	if out != nil || !errors.As(err, &failure) || *failure != (domain.ProcessFailure{
		Code:    "PROCESS_OUTCOME_UNKNOWN",
		Unknown: true,
	}) {
		t.Fatal("full ledger did not return the process ceiling result", out, err)
	}
	if ledgerSize(s.mutations()) != 4096 || operationClaims(s.root) != claims ||
		journal.reserves != reserves || native.selects != selects || native.spawns != spawns {
		t.Fatal("ceiling refusal recorded, claimed or reached an effect")
	}
	if err := s.root.claim("over-ceiling"); err != nil {
		t.Fatal("claim set refused a fresh ID beside a full ledger", err)
	}
}

// ledgerProbeGate is the root's claim gate with a witness: each claim first
// reports whether the operation ledger's gate was free when the claim began.
type ledgerProbeGate struct {
	root   *sync.Mutex
	ledger *SettingsMutationIngress
	free   []bool // guarded by root
}

func (g *ledgerProbeGate) Lock() {
	free := ledgerFree(g.ledger)
	g.root.Lock()
	g.free = append(g.free, free)
}

func (g *ledgerProbeGate) Unlock() {
	g.root.Unlock()
}

// probeConnectorClaims gives the root a claim set over the same root lock
// whose gate records, for every later claim, that the ledger gate was free.
// Only the connector paths claim through it; the Settings ledger keeps the
// claim set it was built with.
func probeConnectorClaims(t *testing.T, s *computerConnector) *ledgerProbeGate {
	t.Helper()
	probe := &ledgerProbeGate{
		root:   &s.root.mu,
		ledger: s.mutations(),
	}
	claims, err := claimcap.New(claimcap.Deps{
		Gate:    probe,
		Revoked: computerfixture.Revoked(s.root.revoked),
	})
	if err != nil {
		t.Fatal(err)
	}
	s.root.mu.Lock()
	s.root.operations = claims
	s.root.mu.Unlock()
	return probe
}

func probedClaims(s *computerConnector, probe *ledgerProbeGate) []bool {
	s.root.mu.Lock()
	defer s.root.mu.Unlock()
	return slices.Clone(probe.free)
}

// R2 and R10. Every connector mutation and process entry claims its operation
// ID in the root's one claim set, never while it holds the ledger gate, and
// the claim it consumed refuses that ID to every other entry point.
func TestConnectorFamilyClaimsOnceOutsideTheLedgerGate(t *testing.T) {
	t.Run("mutation", func(t *testing.T) {
		s, _, _, native, _ := connectorMutationFixture(t)
		probe := probeConnectorClaims(t, s)
		connectorWireResult(t, connectorMutationInvoke(t, s, "computer.workspace.write", "write-op", connectorWireWrite(t, s)))
		if got := probedClaims(s, probe); !slices.Equal(got, []bool{true}) || native.calls != 1 {
			t.Fatal("mutation claimed under the ledger gate or more than once", got)
		}
		if err := s.root.claim("write-op"); err == nil {
			t.Fatal("mutation ID stayed claimable")
		}
	})
	t.Run("process", func(t *testing.T) {
		s, _, n, _ := processWireFixture(t)
		probe := probeConnectorClaims(t, s)
		processWireStarted(t, s)
		if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-op", processWireCancel(t, s)); out.Status != "ok" || n.cancels != 1 {
			t.Fatal("cancel refused", out)
		}
		if got := probedClaims(s, probe); !slices.Equal(got, []bool{true, true}) {
			t.Fatal("process claimed under the ledger gate or more than once", got)
		}
		for _, id := range []string{"wire-process", "cancel-op"} {
			if err := s.root.claim(id); err == nil {
				t.Fatal("process ID stayed claimable", id)
			}
		}
	})
}

// observeProcess and cancelProcess read and cancel one connector process
// operation through the process service.
func (s *computerConnector) observeProcess(ctx context.Context, slot *connectorSlot, operation string, request processWindow) (*process.Reading, error) {
	out, err := processsvc.For(s.Runs(), s.SlotPort(slot), nil).ReadProcess(ctx, request.query(operation))
	if err != nil {
		return nil, err
	}
	return out.Reading, nil
}

func (s *computerConnector) cancelProcess(ctx context.Context, slot *connectorSlot, cancelOperation, operation, handle string) (*processsvc.CancelProcessResult, error) {
	out, err := processsvc.For(s.Runs(), s.SlotPort(slot), nil).CancelProcess(ctx, processsvc.CancelProcessCommand{
		CancelOperationID: cancelOperation,
		OperationID:       operation,
		Handle:            handle,
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// connectorShellRequest is the shell input the composed tests select with.
type connectorShellRequest = process.ShellInput

// MatchesPolicy finds the policy of every snapshot unchanged.
func (*connectorProcessNativeDouble) MatchesPolicy(authority.Snapshot) bool { return true }
