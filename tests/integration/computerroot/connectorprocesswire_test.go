package computerroot_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	ledgercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/ledger"
	writecap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/ledger"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/output"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/process"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Real registered connector methods and Computer/process owners. The endpoint,
// native producer, physical observation and durable repository are doubles.
// No shell, OS process, socket, native qualification or external caller runs.
type processWireNative struct {
	*connectorProcessNativeDouble
	requests     []connectorShellRequest
	cancels      int
	cancelIO     func()
	cancelErr    error
	cancelStatus process.CancelStatus
	selection    shellDouble
}

func (n *processWireNative) selectShell(ctx context.Context, lease capabilityport.Execution, request connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
	n.requests = append(n.requests, request)
	if n.selection != nil {
		return n.selection(ctx, lease, request)
	}
	_, _, err := n.selectLaunch(ctx, lease)
	return n, n, err
}

func (n *processWireNative) Spawn(ctx context.Context, request clientport.Spawn) (clientport.Child, error) {
	if _, err := n.connectorProcessNativeDouble.Spawn(ctx, request); err != nil {
		return nil, err
	}
	return n, nil
}

func (n *processWireNative) Cancel(context.Context) (*clientport.CancelReceipt, error) {
	if !n.unlocked() {
		return nil, errors.New("cancel under owners")
	}
	n.cancels++
	if n.cancelIO != nil {
		n.cancelIO()
	}
	if n.cancelErr != nil {
		return nil, n.cancelErr
	}
	status := n.cancelStatus
	if status == "" {
		status = process.CancelStatusRequested
	}
	return &clientport.CancelReceipt{
		Handle: n.Handle(),
		Status: status,
	}, nil
}

func processWireFixture(t *testing.T) (*computerConnector, *connectorProcessJournalDouble, *processWireNative, wire.ComputerConnectorOpen) {
	t.Helper()
	return processWireFixtureWithPolicy(t, authority.FilePolicy(""))
}

func processWireFixtureWithPolicy(t *testing.T, policy authority.FilePolicy) (*computerConnector, *connectorProcessJournalDouble, *processWireNative, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, journal, native, launch := connectorProcessFixture(t)
	access.approval.FilePolicy = policy
	access.PutApproval(access.approval)
	launch.Publication = s.root.approve(access.approval)
	connectorClose(t, s)
	n := &processWireNative{connectorProcessNativeDouble: native}
	s.root.processes = shellDouble(n.selectShell)
	connectorOpen(t, s, "wire-open", launch)
	return s, journal, n, launch
}

func processWireStart(t *testing.T, s *computerConnector) wire.ComputerConnectorProcessStart {
	t.Helper()
	return wire.ComputerConnectorProcessStart{
		Execution:   connectorEndpointOf(t, s).current(t).Execution,
		CallId:      "start-call",
		WorkspaceId: new("work"),
		RelativeCwd: ".",
		Command:     "synthetic command",
		Write:       new(false),
	}
}

func processWireStarted(t *testing.T, s *computerConnector) *wire.ComputerConnectorProcessStarted {
	t.Helper()
	out := connectorMutationInvoke(t, s, "computer.process.start", "wire-process", processWireStart(t, s))
	var value wire.ComputerConnectorProcessStarted
	if out.Status != "ok" || json.Unmarshal(out.Data, &value) != nil || wire.Validate("ComputerConnectorProcessStarted", out.Data) != nil {
		t.Fatal("start refused", out.Status, out.Code)
	}
	return &value
}

func processWireRead(t *testing.T, s *computerConnector) wire.ComputerConnectorProcessRead {
	t.Helper()
	return wire.ComputerConnectorProcessRead{
		Execution:    connectorEndpointOf(t, s).current(t).Execution,
		CallId:       "read-call",
		OperationId:  "wire-process",
		Handle:       "retained-child",
		StdoutOffset: "0",
		StderrOffset: "0",
	}
}

func processWireCancel(t *testing.T, s *computerConnector) wire.ComputerConnectorProcessCancel {
	t.Helper()
	return wire.ComputerConnectorProcessCancel{
		Execution:   connectorEndpointOf(t, s).current(t).Execution,
		CallId:      "cancel-call",
		OperationId: "wire-process",
		Handle:      "retained-child",
	}
}

func TestConnectorProcessWireNormalStartupDoesNotAdvertiseUnqualifiedShell(t *testing.T) {
	s, _, _, _, launch := connectorProcessFixture(t)
	connectorClose(t, s)
	s.root.processes = nil // the normal composition has no process owner
	connectorOpen(t, s, "normal-open", launch)
	for _, name := range []string{"computer.process.start", "computer.process.read", "computer.process.cancel"} {
		if connectorEndpointOf(t, s).methods[name].Handle != nil {
			t.Fatal("unqualified method exposed", name)
		}
	}
	// The absent selection withholds only Shell: the approved file writes stay.
	for _, name := range []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.read"} {
		if connectorEndpointOf(t, s).methods[name].Handle == nil {
			t.Fatal("an absent Shell withheld a file method", name)
		}
	}
	route := *connectorSlotHandle(t, s).Attachment().Route
	route.Renewal = nil
	if _, err := route.Admit(context.Background(), "shell"); err == nil {
		t.Fatal("normal startup admitted Shell")
	}
}

func TestConnectorProcessWireRetainsOnlyPreFilteredAuditCommand(t *testing.T) {
	for _, test := range []struct {
		name   string
		filter output.Filter
		state  string
		text   string
	}{
		{"refused", refusedAudit, "unavailable", ""},
		{"filtered", func(s string) (string, error) { return s, nil }, "filtered", "[REDACTED]"},
		{"failure", func(string) (string, error) { panic("PRIVATE-PANIC") }, "unavailable", ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, journal, native, _ := processWireFixture(t)
			s.AuditFilter = test.filter
			publisher := &connectorProcessPublisherDouble{
				connectorProcessJournalDouble: journal,
				s:                             s,
				digest:                        strings.Repeat("a", 64),
			}
			s.mutations().dependencies.Repository = publisher
			request := processWireStart(t, s)
			request.Command = "git --password=PRIVATE-COMMAND"
			request.Stdin = new(string)
			*request.Stdin = "PRIVATE-STDIN"
			out := connectorMutationInvoke(t, s, "computer.process.start", "wire-process", request)
			if out.Status != "ok" || native.spawns != 1 {
				t.Fatal("audit affected process start")
			}
			native.terminal = true
			completeProcess(t, s, native.connectorProcessNativeDouble, "wire-process")
			encoded := processEndBytes(t, s, "wire-process", journal.scope.Host.BuildID, journal.scope.Host.RuntimeID)
			var fact wire.ComputerProcessTerminalAudit
			if json.Unmarshal(encoded, &fact) != nil || fact.AuditDetails == nil {
				t.Fatal("original process end unavailable", string(encoded))
			}
			command, text := fact.AuditDetails.Command, ""
			if command.Text != nil {
				text = *command.Text
			}
			if command.State != test.state || text != test.text || strings.Contains(string(encoded), "PRIVATE-") {
				t.Fatal("unfiltered input escaped into audit data")
			}
		})
	}
}

func TestConnectorProcessWireOneStartReadAndReconnect(t *testing.T) {
	s, j, n, launch := processWireFixture(t)
	started := processWireStarted(t, s)
	if started.OperationId != "wire-process" || started.Handle != n.Handle() || j.reserves != 1 || n.spawns != 1 || len(n.requests) != 1 || n.requests[0].Command != "synthetic command" {
		t.Fatal("wrong selected start")
	}
	if out := connectorMutationInvoke(t, s, "computer.process.start", "wire-process", processWireStart(t, s)); out.Status != "unknown" || n.spawns != 1 || j.reserves != 1 {
		t.Fatal("duplicate dispatched")
	}
	read := processWireRead(t, s)
	out := connectorMutationInvoke(t, s, "computer.process.read", "", read)
	var result wire.ComputerConnectorProcessResult
	if out.Status != "ok" || json.Unmarshal(out.Data, &result) != nil || result.State != "running" || result.StdoutBase64 != "c2F2ZWQ=" || result.StderrBase64 != "ZXJy" || result.StdoutNext != "5" {
		t.Fatal("read lost exact output", out.Status, out.Code)
	}
	connectorClose(t, s)
	launch.RuntimeId = "next-runtime"
	connectorOpen(t, s, "next-open", launch)
	n.terminal = true
	out = connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s))
	if out.Status != "ok" || json.Unmarshal(out.Data, &result) != nil || result.State != "terminal" || result.ExitCode == nil || *result.ExitCode != 7 || result.Execution == read.Execution || j.reserves != 1 || n.spawns != 1 {
		t.Fatal("reconnect replaced original owner", out.Status, out.Code)
	}
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-reconnected", processWireCancel(t, s)); out.Status != "refused" || n.cancels != 0 {
		t.Fatal("reconnect restored control")
	}
}

func TestConnectorProcessWireRejectsUntrustedInputBeforeOwner(t *testing.T) {
	for _, kind := range []string{"root", "escape", "write-mismatch", "cwd-mismatch", "workspace", "nul", "command-limit", "stdin-limit", "execution", "unknown-field", "effectless", "id-collision"} {
		t.Run(kind, func(t *testing.T) {
			s, j, n, _ := processWireFixture(t)
			in := processWireStart(t, s)
			effect := "wire-process"
			var raw any
			switch kind {
			case "root":
				in.RelativeCwd = "/outside"
			case "escape":
				in.RelativeCwd = "../other"
			case "write-mismatch":
				in.Write = new(true)
			case "cwd-mismatch":
				in.RelativeCwd = "other"
			case "workspace":
				in.WorkspaceId = new("other")
			case "nul":
				in.Command = "one\x00two"
			case "command-limit":
				in.Command = strings.Repeat("x", 65537)
			case "stdin-limit":
				input := strings.Repeat("x", 262145)
				in.Stdin = &input
			case "execution":
				in.Execution.SessionId = "other"
			case "effectless":
				effect = ""
			case "id-collision":
				effect = "wire-open"
			case "unknown-field":
				b, _ := json.Marshal(in)
				var m map[string]any
				_ = json.Unmarshal(b, &m)
				m["root"] = "/outside"
				raw = m
			}
			if raw == nil {
				raw = in
			}
			if out := connectorMutationInvoke(t, s, "computer.process.start", effect, raw); out.Status == "ok" || j.reserves != 0 || n.spawns != 0 {
				t.Fatal("malformed or crossed input reached execution")
			}
		})
	}
}

func TestConnectorProcessWireEveryCurrentExecutionFieldIsBound(t *testing.T) {
	changes := []func(*wire.ComputerConnectorExecution){func(v *wire.ComputerConnectorExecution) { v.OwnerId = "other" }, func(v *wire.ComputerConnectorExecution) { v.SessionId = "other" }, func(v *wire.ComputerConnectorExecution) { v.TaskId = "other" }, func(v *wire.ComputerConnectorExecution) { v.TaskEpoch = "2" }, func(v *wire.ComputerConnectorExecution) { v.ParticipantId = "other" }, func(v *wire.ComputerConnectorExecution) { v.TurnId = "other" }, func(v *wire.ComputerConnectorExecution) { v.Generation = "2" }}
	for _, change := range changes {
		s, _, n, _ := processWireFixture(t)
		processWireStarted(t, s)
		read := processWireRead(t, s)
		change(&read.Execution)
		if out := connectorMutationInvoke(t, s, "computer.process.read", "", read); out.Status == "ok" || n.reads != 0 || n.probes != 0 {
			t.Fatal("crossed read reached child")
		}
		cancel := processWireCancel(t, s)
		change(&cancel.Execution)
		if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-crossed", cancel); out.Status == "ok" || n.cancels != 0 {
			t.Fatal("crossed cancel reached child")
		}
	}
}

func TestConnectorProcessWireCancelRetainsOneAckWithoutSettlement(t *testing.T) {
	s, _, n, _ := processWireFixture(t)
	processWireStarted(t, s)
	for _, id := range []string{"cancel-first", "cancel-observe"} {
		out := connectorMutationInvoke(t, s, "computer.process.cancel", id, processWireCancel(t, s))
		var result wire.ComputerConnectorProcessCancelled
		if out.Status != "ok" || json.Unmarshal(out.Data, &result) != nil || result.Status != "requested" || result.CancelOperationId != id || result.OperationId != "wire-process" || n.cancels != 1 {
			t.Fatal("cancel ACK repeated effect or lost identities", out.Status, out.Code)
		}
	}
	if ledgerSettled(s.mutations(), "wire-process") {
		t.Fatal("cancel ACK settled command")
	}
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-first", processWireCancel(t, s)); out.Status == "ok" || n.cancels != 1 {
		t.Fatal("duplicate cancel operation reused")
	}
}

func TestConnectorProcessWireCancellationFailurePermanentlyFencesOwner(t *testing.T) {
	s, _, n, _ := processWireFixture(t)
	processWireStarted(t, s)
	n.cancelErr = errors.New("lost cancellation ACK")
	n.cancelIO = func() {
		if ledgerSettled(s.mutations(), "wire-process") {
			t.Fatal("retirement may pass during cancel")
		}
	}
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-first", processWireCancel(t, s)); out.Status != "unknown" || n.cancels != 1 {
		t.Fatal("lost cancel upgraded")
	}
	n.cancelErr = nil
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-new", processWireCancel(t, s)); out.Status != "unknown" || n.cancels != 1 {
		t.Fatal("unknown cancel retried")
	}
	if out := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s)); out.Status != "unknown" || n.reads != 0 {
		t.Fatal("live bytes cleared control uncertainty")
	}
	n.terminal = true
	if snapshot := completeProcess(t, s, n.connectorProcessNativeDouble, "wire-process"); snapshot.CollectionErr == nil || n.reads != 0 {
		t.Fatal("terminal retention cleared control uncertainty")
	}
}

func TestConnectorProcessWireWrongCancelHandleDoesNotPoisonOriginal(t *testing.T) {
	s, _, n, _ := processWireFixture(t)
	processWireStarted(t, s)
	wrong := processWireCancel(t, s)
	wrong.Handle = "other"
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-wrong", wrong); out.Status != "refused" || n.cancels != 0 {
		t.Fatal("wrong handle dispatched")
	}
	if out := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s)); out.Status != "ok" {
		t.Fatal("known refusal poisoned original")
	}
}

func TestConnectorProcessWireLateCancelWithdrawalCannotDiscloseAck(t *testing.T) {
	s, _, n, _ := processWireFixture(t)
	processWireStarted(t, s)
	n.cancelIO = connectorSlotHandle(t, s).Attachment().Guard.Close
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-late", processWireCancel(t, s)); out.Status != "unknown" || n.cancels != 1 {
		t.Fatal("late stale cancellation ACK disclosed", out.Status, out.Code)
	}
	// Nothing was collected or published: only the lost cancel makes it unknown.
	record, snapshot := processSnapshot(s, "wire-process")
	if record.Settled || !record.Facts.Unknown || snapshot.CollectionErr != nil || snapshot.Publication != "" {
		t.Fatal("lost current cancellation settled")
	}
}

func TestConnectorProcessWireRepeatedHostMetadataCannotRestoreControl(t *testing.T) {
	s, _, n, launch := processWireFixture(t)
	processWireStarted(t, s)
	original := *connectorEndpointOf(t, s).current(t)
	connectorClose(t, s)
	connectorOpen(t, s, "same-metadata-reopen", launch)
	// The wire results show a distinct connector (a new execution) with
	// identical host metadata (the same binding and launch input).
	if reopened := connectorEndpointOf(t, s).current(t); reopened.Execution == original.Execution || reopened.Endpoint.Binding != original.Endpoint.Binding {
		t.Fatal("fixture did not replace the connector with identical host metadata")
	}
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-new-owner", processWireCancel(t, s)); out.Status != "refused" || n.cancels != 0 {
		t.Fatal("replacement connector restored original process control", out.Status, out.Code, n.cancels)
	}
	if out := connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s)); out.Status != "ok" || n.reads != 1 {
		t.Fatal("current observation was incorrectly removed", out.Status, out.Code)
	}
}

func TestConnectorProcessWireRejectsCrossedReadData(t *testing.T) {
	for _, change := range []func(*process.Reading){
		func(v *process.Reading) { v.Observation.Handle = "other" }, func(v *process.Reading) { v.Observation.StdoutNext++ }, func(v *process.Reading) { v.Observation.Stdout = nil }, func(v *process.Reading) { v.Observation.Stdout = append(v.Observation.Stdout, '\n') }, func(v *process.Reading) { v.Observation.StdoutBytes = process.MaximumOutput }, func(v *process.Reading) { v.Observation.ExitSignal = 129 },
	} {
		s, _, n, _ := processWireFixture(t)
		processWireStarted(t, s)
		in := processWireRead(t, s)
		out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), in.OperationId, processWindow{Handle: n.Handle()})
		if err != nil {
			t.Fatal(err)
		}
		change(out)
		if result, err := processReadWire(connectorSlotHandle(t, s), in, out); err == nil || result != nil {
			t.Fatal("crossed result serialized")
		}
	}
	s, _, n, _ := processWireFixture(t)
	processWireStarted(t, s)
	out, err := s.observeProcess(context.Background(), connectorSlotHandle(t, s), processWireRead(t, s).OperationId, processWindow{Handle: n.Handle()})
	if err != nil || !factsAllowState(*out) {
		t.Fatal(out, err)
	}
	for _, change := range []func(*process.Reading){
		func(v *process.Reading) { v.State = process.Terminal }, func(v *process.Reading) { v.Observation.ExitSignal = 1 },
	} {
		bad := *out
		change(&bad)
		if factsAllowState(bad) {
			t.Fatal("contradictory facts allowed", bad)
		}
	}
}

func TestConnectorProcessWireReadOffsetsAndEffectKind(t *testing.T) {
	for _, offset := range []string{"01", "-1", "4194305", "18446744073709551616"} {
		s, _, n, _ := processWireFixture(t)
		processWireStarted(t, s)
		in := processWireRead(t, s)
		in.StdoutOffset = offset
		if out := connectorMutationInvoke(t, s, "computer.process.read", "", in); out.Status == "ok" || n.reads != 0 || n.probes != 0 {
			t.Fatal("invalid offset reached child")
		}
	}
	s, _, n, _ := processWireFixture(t)
	processWireStarted(t, s)
	if out := connectorMutationInvoke(t, s, "computer.process.read", "effect", processWireRead(t, s)); out.Status == "ok" || n.reads != 0 {
		t.Fatal("read accepted effect identity")
	}
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "", processWireCancel(t, s)); out.Status == "ok" || n.cancels != 0 {
		t.Fatal("cancel missing effect identity")
	}
}

func TestConnectorProcessWirePreservesPreparationAcrossAllWrappers(t *testing.T) {
	for _, tc := range connectorPreparationCases() {
		t.Run(tc.name, func(t *testing.T) {
			s, journal, native, _ := processWireFixtureWithPolicy(t, authority.RootScopedFiles)
			preparations := 0
			native.selection = shellDouble(func(ctx context.Context, lease capabilityport.Execution, _ connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
				if err := askShellLease(ctx, lease); err != nil {
					return nil, nil, err
				}
				preparations++
				return nil, nil, tc.err
			})
			out := connectorMutationInvoke(t, s, "computer.process.start", "preparation-operation", processWireStart(t, s))
			status := "refused"
			if tc.outcome == "outcome_unknown" {
				status = "unknown"
			}
			if out.Status != status || out.Code != tc.code || len(out.Data) != 0 || preparations != 1 || journal.reserves != 0 || native.spawns != 0 {
				t.Fatal("wire preparation classification was lost or leaked", out.Status, out.Code, preparations)
			}
			if out := connectorMutationInvoke(t, s, "computer.process.start", "preparation-operation", processWireStart(t, s)); out.Status != "unknown" || preparations != 1 {
				t.Fatal("preparation outcome permitted replay")
			}
		})
	}
}

func TestConnectorCancelAfterPublishedExitDoesNotSignalOrInventUnknown(t *testing.T) {
	for _, mode := range []string{"known", "wrong-handle", "unknown-cancel", "lost-publication"} {
		t.Run(mode, func(t *testing.T) {
			s, journal, n, _ := processWireFixture(t)
			publisher := &connectorProcessPublisherDouble{
				connectorProcessJournalDouble: journal,
				s:                             s,
				digest:                        strings.Repeat("a", 64),
			}
			s.mutations().dependencies.Repository = publisher
			started := processWireStarted(t, s)
			published := publisher.digest
			switch mode {
			case "unknown-cancel":
				// A cancel of the running child loses its acknowledgement.
				n.cancelErr, published = errors.New("lost original cancel ACK"), ""
				if out := connectorMutationInvoke(t, s, "computer.process.cancel", "lost-cancel", processWireCancel(t, s)); out.Status != "unknown" {
					t.Fatal("lost cancel was not unknown", out.Status, out.Code)
				}
				n.cancelErr = nil
			case "lost-publication":
				publisher.err, published = errors.New("saved bytes with lost ACK"), ""
			}
			signals := n.cancels
			n.terminal = true
			if snapshot := completeProcess(t, s, n.connectorProcessNativeDouble, started.OperationId); snapshot.Publication != published {
				t.Fatal(snapshot.CollectionErr)
			}
			before := ""
			if published != "" {
				// Once its output is released nothing else writes the attempt.
				before = awaitProcessReleased(t, s, started.OperationId).Publication
			}
			request := processWireCancel(t, s)
			code, status := "PROCESS_ALREADY_EXITED", "refused"
			switch mode {
			case "wrong-handle":
				request.Handle = "other-handle"
				code = "PROCESS_HANDLE_MISMATCH"
			case "unknown-cancel", "lost-publication":
				code = "PROCESS_OUTCOME_UNKNOWN"
				status = "unknown"
			}
			// A refusal that left a cancel in flight would refuse the second
			// one as unavailable.
			for _, id := range []string{"late-cancel", "later-cancel"} {
				out := connectorMutationInvoke(t, s, "computer.process.cancel", id, request)
				if out.Status != status || out.Code != code || n.cancels != signals || operationClaimed(s.root, id) {
					t.Fatalf("unexpected control: %+v signals=%d", out, n.cancels)
				}
			}
			after, snapshot := processSnapshot(s, started.OperationId)
			if mode == "known" && (after.Facts.Unknown || snapshot.Publication != before || !after.Settled) {
				t.Fatal("known exit changed original settlement")
			}
			// The two cancels above were answered unknown by the lost cancel
			// alone: nothing was published.
			if mode == "unknown-cancel" && (!after.Facts.Unknown || snapshot.Publication != "") {
				t.Fatal("old unknown cleared")
			}
		})
	}
}

// Real Go owner/collector/wire, controlled native child and journal. This checks
// publication ordering, not actual POSIX group cleanup or Electron reopening.
func TestConnectorNoOpCancelBeforeExitPublicationDrainsWithoutRewritingResult(t *testing.T) {
	s, journal, child, _ := processWireFixture(t)
	publisher := &connectorProcessPublisherDouble{
		connectorProcessJournalDouble: journal,
		s:                             s,
		digest:                        strings.Repeat("a", 64),
	}
	s.mutations().dependencies.Repository = publisher
	processWireStarted(t, s)
	child.terminal, child.cancelStatus = true, process.CancelStatusAlreadyTerminal
	out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-after-reap", processWireCancel(t, s))
	var cancelled wire.ComputerConnectorProcessCancelled
	if out.Status != "ok" || json.Unmarshal(out.Data, &cancelled) != nil || cancelled.Status != "already_terminal" || child.cancels != 1 {
		t.Fatal("no-op Cancel poisoned the reaped process", out)
	}
	record, _ := processSnapshot(s, "wire-process")
	premature := record.Settled || publisher.publishes != 0 || record.Facts.Unknown
	if premature {
		t.Fatal("Cancel ACK published or settled an unobserved exit")
	}
	done := processCollectionDone(s, "wire-process")
	close(child.completed)
	awaitProcessCollectionDone(t, done)
	if publisher.publishes != 1 || publisher.result == nil || publisher.result.Observation.GroupCleanup != process.CleanupConfirmed || s.Commands().DrainProcesses(context.Background()) != nil {
		t.Fatal("original exit and cleanup did not close the operation exactly once")
	}
	if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-after-publication", processWireCancel(t, s)); out.Status != "refused" || child.cancels != 1 || publisher.publishes != 1 {
		t.Fatal("late Cancel overwrote or repeated the published result", out)
	}
}

func TestConnectorNativeRefusalWirePreservesOnlyClosedReason(t *testing.T) {
	for _, reason := range []string{"admission_policy", "confinement_policy", "executable_integrity", "workspace_root_identity", "cwd_fence", "directory_policy", "filesystem_policy", "runtime_integrity", "helper_preflight", "unclassified", "future", "/outside token=fixture"} {
		want := reason
		if reason == "future" || reason == "/outside token=fixture" {
			want = "unclassified"
		}
		for _, err := range []error{
			&domain.ProcessFailure{
				Code:                "PROCESS_NATIVE_REFUSED",
				NativeRefusalReason: domain.NativeRefusalReason(reason),
			},
		} {
			out := processrpc.ProcessOutcome(err)
			if out.Status != "refused" || out.Code != "PROCESS_NATIVE_REFUSED" || out.NativeRefusalReason != want {
				t.Fatal(out)
			}
			encoded, _ := json.Marshal(wire.Outcome{
				Status:    out.Status,
				RequestId: "call",
				Context: wire.Context{
					ProfileId:         "profile",
					BackendGeneration: "generation",
				},
				Code:                &out.Code,
				NativeRefusalReason: &out.NativeRefusalReason,
			})
			if wire.Validate("Outcome", encoded) != nil || strings.Contains(string(encoded), "token=") {
				t.Fatalf("invalid/unsafe wire: %s", encoded)
			}
		}
	}
}

// Every refusal and unknown outcome of the three connector process methods,
// with its exact wire bytes, the claim it leaves and the effects it reaches.
// A pre-effect refusal outside the process vocabulary (a crossed execution, a
// claim refused by the shared claim set) reports PROCESS_OUTCOME_UNKNOWN today.
func TestConnectorProcessWireExactOutcomePerRefusal(t *testing.T) {
	unknown := envelope.Outcome{
		Status: "unknown",
		Code:   "PROCESS_OUTCOME_UNKNOWN",
	}
	refused := func(code string) envelope.Outcome {
		return envelope.Outcome{
			Status: "refused",
			Code:   code,
		}
	}
	invalid := refused("invalid_ingress_request")
	change := func(s *computerConnector, edit func(*ledger.State)) {
		editLedgerState(s.mutations(), edit)
	}
	freeze := func(s *computerConnector) {
		if _, err := s.mutations().Freeze(context.Background(), ledgercap.FreezeCommand{Unknown: errors.New("retired")}); err != nil {
			t.Fatal(err)
		}
	}
	reserve := func(s *computerConnector) {
		if !reserveRecovery(s) {
			t.Fatal("the settled ledger refused the reservation")
		}
	}
	start := func(s *computerConnector) (string, string, any) {
		return "computer.process.start", "start-op", processWireStart(t, s)
	}
	read := func(s *computerConnector) (string, string, any) {
		return "computer.process.read", "", processWireRead(t, s)
	}
	cancel := func(s *computerConnector) (string, string, any) {
		return "computer.process.cancel", "cancel-op", processWireCancel(t, s)
	}
	// loseCancel cancels the running child and loses the acknowledgement.
	loseCancel := func(s *computerConnector, _ *connectorProcessJournalDouble, n *processWireNative) {
		n.cancelErr = errors.New("lost original cancel ACK")
		connectorExactOutcome(t, "lost-cancel", connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-lost", processWireCancel(t, s)), unknown)
		n.cancelErr = nil
	}
	// capturing and captured hold the publication of the cancel-capturing case.
	capturing, captured := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(captured) })
	for _, tc := range []struct {
		name    string
		started bool
		// publisher configures a publisher that stands before the start.
		publisher func(*testing.T, *connectorProcessPublisherDouble)
		prepare   func(*computerConnector, *connectorProcessJournalDouble, *processWireNative)
		// hold leaves an owner held while the request is made.
		hold     func(*testing.T, *computerConnector, *processWireNative)
		request  func(*computerConnector) (method, operation string, body any)
		want     envelope.Outcome
		claimed  bool
		reserves int
		spawns   int // -1 for none despite a reservation
		cancels  int
	}{
		{
			name: "start-effectless",
			request: func(s *computerConnector) (string, string, any) {
				return "computer.process.start", "", processWireStart(t, s)
			},
			want: invalid,
		},
		{
			name: "start-crossed-execution",
			request: func(s *computerConnector) (string, string, any) {
				in := processWireStart(t, s)
				in.Execution.TurnId = "other"
				return "computer.process.start", "start-op", in
			},
			want: unknown,
		},
		{
			name: "start-claimed-elsewhere",
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				if err := s.root.claim("start-op"); err != nil {
					t.Fatal(err)
				}
			},
			request: start,
			want:    unknown,
			claimed: true,
		},
		{
			name: "start-duplicate",
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				endAttempt(writesLedger(s.mutations()), "start-op", new(writecap.Attempt), settled)
				// The connector claims on a set of its own from here: a claim the
				// duplicate reaches would stay in it.
				probeConnectorClaims(t, s)
			},
			request: start,
			want:    unknown,
		},
		{
			name: "start-frozen",
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				freeze(s)
			},
			request: start,
			want:    unknown,
		},
		{
			name: "start-draining",
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				change(s, func(v *ledger.State) { v.Draining = true })
			},
			request: start,
			want:    unknown,
		},
		{
			name: "start-reserved",
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				reserve(s)
			},
			request: start,
			want:    unknown,
		},
		{
			name: "start-no-reservation",
			prepare: func(s *computerConnector, j *connectorProcessJournalDouble, _ *processWireNative) {
				s.mutations().dependencies.Repository = j.chatMutationJournal
			},
			request: start,
			want:    refused("PROCESS_UNAVAILABLE"),
			claimed: true,
		},
		{
			name: "start-lost-reservation",
			prepare: func(_ *computerConnector, j *connectorProcessJournalDouble, _ *processWireNative) {
				j.reserveFail = true
			},
			request: start,
			want: envelope.Outcome{
				Status: "unknown",
				Code:   "PROCESS_RESERVATION_UNKNOWN",
			},
			claimed:  true,
			reserves: 1,
			spawns:   -1,
		},
		{
			name: "start-scope-refused",
			prepare: func(_ *computerConnector, _ *connectorProcessJournalDouble, n *processWireNative) {
				n.seal.Cwd = "/disposable/other"
			},
			request: start,
			want:    refused("PROCESS_PREPARATION_SCOPE_REFUSED"),
			claimed: true,
		},
		{
			name:    "read-effect",
			started: true,
			request: func(s *computerConnector) (string, string, any) {
				return "computer.process.read", "read-op", processWireRead(t, s)
			},
			want:     invalid,
			reserves: 1,
		},
		{
			name:    "read-crossed-execution",
			started: true,
			request: func(s *computerConnector) (string, string, any) {
				in := processWireRead(t, s)
				in.Execution.TurnId = "other"
				return "computer.process.read", "", in
			},
			want:     unknown,
			reserves: 1,
		},
		{name: "read-absent", request: read, want: refused("PROCESS_RESULT_UNAVAILABLE")},
		{
			name: "read-file-record",
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				endAttempt(writesLedger(s.mutations()), "wire-process", new(writecap.Attempt), settled)
			},
			request: read,
			want:    refused("PROCESS_HANDLE_MISMATCH"),
		},
		{
			name: "read-pending",
			hold: func(t *testing.T, s *computerConnector, n *processWireNative) {
				// The start is held in its preparation, so its record is pending.
				entered, proceed := make(chan struct{}), make(chan struct{})
				n.selection = shellDouble(func(context.Context, capabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
					close(entered)
					<-proceed
					return nil, nil, errors.New("the held preparation ends")
				})
				in := processWireStart(t, s)
				finished := beside(func() error {
					connectorMutationInvoke(t, s, "computer.process.start", "wire-process", in)
					return nil
				})
				t.Cleanup(func() {
					close(proceed)
					awaitEnded(t, finished)
				})
				awaitHeld(t, entered, finished)
			},
			request: read,
			want:    unknown,
		},
		{
			name: "read-ownerless",
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, n *processWireNative) {
				// A start refused in its preparation leaves a settled record
				// without an engine.
				n.selection = shellDouble(func(context.Context, capabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
					return nil, nil, errors.New("no preparation")
				})
				if out := connectorMutationInvoke(t, s, "computer.process.start", "wire-process", processWireStart(t, s)); out.Status == "ok" {
					t.Fatal("start without a preparation")
				}
			},
			request: read,
			want:    refused("PROCESS_UNAVAILABLE"),
		},
		{
			name:     "read-cancel-unknown",
			started:  true,
			prepare:  loseCancel,
			request:  read,
			want:     unknown,
			reserves: 1,
			cancels:  1,
		},
		{
			name:    "cancel-same-operation",
			started: true,
			request: func(s *computerConnector) (string, string, any) {
				return "computer.process.cancel", "wire-process", processWireCancel(t, s)
			},
			want:     invalid,
			claimed:  true,
			reserves: 1,
		},
		{name: "cancel-absent", request: cancel, want: refused("PROCESS_UNAVAILABLE")},
		{
			name:    "cancel-crossed-execution",
			started: true,
			request: func(s *computerConnector) (string, string, any) {
				in := processWireCancel(t, s)
				in.Execution.TurnId = "other"
				return "computer.process.cancel", "cancel-op", in
			},
			want:     unknown,
			reserves: 1,
		},
		{
			name:    "cancel-frozen",
			started: true,
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				freeze(s)
			},
			request:  cancel,
			want:     refused("PROCESS_UNAVAILABLE"),
			reserves: 1,
		},
		{
			name:    "cancel-reserved",
			started: true,
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				change(s, func(v *ledger.State) { v.Reserved = identity.ChatGPT })
			},
			request:  cancel,
			want:     refused("PROCESS_UNAVAILABLE"),
			reserves: 1,
		},
		{
			name:    "cancel-capturing",
			started: true,
			publisher: func(t *testing.T, p *connectorProcessPublisherDouble) {
				p.after = func() { close(capturing); <-captured }
			},
			hold: func(t *testing.T, s *computerConnector, n *processWireNative) {
				// The collector holds the capture while its publication is held.
				n.terminal = true
				done := processCollectionDone(s, "wire-process")
				record, _ := processSnapshot(s, "wire-process")
				p := record.Process
				close(n.completed)
				finished := beside(func() error { <-done; return p.CollectionErr() })
				t.Cleanup(func() {
					release()
					awaitEnded(t, finished)
				})
				awaitHeld(t, capturing, finished)
			},
			request:  cancel,
			want:     refused("PROCESS_UNAVAILABLE"),
			reserves: 1,
		},
		{name: "cancel-unknown", started: true, prepare: loseCancel, request: cancel, want: unknown, reserves: 1, cancels: 1},
		{
			name:    "cancel-unacknowledged-publication",
			started: true,
			publisher: func(_ *testing.T, p *connectorProcessPublisherDouble) {
				p.err = errors.New("saved bytes with lost ACK")
			},
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, n *processWireNative) {
				n.terminal = true
				completeProcess(t, s, n.connectorProcessNativeDouble, "wire-process")
			},
			request:  cancel,
			want:     unknown,
			reserves: 1,
		},
		{
			name:    "cancel-withdrawn",
			started: true,
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				connectorSlotHandle(t, s).Attachment().Guard.Close()
			},
			request:  cancel,
			want:     refused("PROCESS_UNAVAILABLE"),
			reserves: 1,
		},
		{
			name:    "cancel-claimed-elsewhere",
			started: true,
			prepare: func(s *computerConnector, _ *connectorProcessJournalDouble, _ *processWireNative) {
				if err := s.root.claim("cancel-op"); err != nil {
					t.Fatal(err)
				}
			},
			request:  cancel,
			want:     unknown,
			claimed:  true,
			reserves: 1,
		},
		{
			name:    "cancel-wrong-handle",
			started: true,
			request: func(s *computerConnector) (string, string, any) {
				in := processWireCancel(t, s)
				in.Handle = "other-child"
				return "computer.process.cancel", "cancel-op", in
			},
			want:     refused("PROCESS_HANDLE_MISMATCH"),
			claimed:  true,
			reserves: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, journal, n, _ := processWireFixture(t)
			if tc.publisher != nil {
				publisher := &connectorProcessPublisherDouble{
					connectorProcessJournalDouble: journal,
					s:                             s,
					digest:                        strings.Repeat("a", 64),
				}
				s.mutations().dependencies.Repository = publisher
				tc.publisher(t, publisher)
			}
			if tc.started {
				processWireStarted(t, s)
			}
			if tc.prepare != nil {
				tc.prepare(s, journal, n)
			}
			if tc.hold != nil {
				tc.hold(t, s, n)
			}
			method, operation, body := tc.request(s)
			connectorExactOutcome(t, tc.name, connectorMutationInvoke(t, s, method, operation, body), tc.want)
			if operation != "" && operationClaimed(s.root, operation) != tc.claimed {
				t.Fatal("claim state changed", operationClaimed(s.root, operation))
			}
			spawns := tc.reserves
			if tc.spawns < 0 {
				spawns = 0
			}
			if journal.reserves != tc.reserves || n.spawns != spawns || n.cancels != tc.cancels {
				t.Fatal("effects", journal.reserves, n.spawns, n.cancels)
			}
			if tc.name == "cancel-claimed-elsewhere" {
				// A refused cancel claim consumes no control: the cancel flag is
				// cleared and a fresh cancel ID still reaches the child once.
				record, _ := processSnapshot(s, "wire-process")
				unknown := record.Facts.Unknown
				if unknown {
					t.Fatal("refused cancel claim consumed control", unknown)
				}
				if out := connectorMutationInvoke(t, s, "computer.process.cancel", "cancel-fresh", processWireCancel(t, s)); out.Status != "ok" || n.cancels != 1 {
					t.Fatal("fresh cancel refused", out)
				}
			}
		})
	}
}

// A process start or collection whose outcome may have happened is never
// retried: the same operation ID is refused as unknown with no second
// reservation or spawn, a read stays unknown, and retirement stays fenced.
func TestConnectorProcessWireUnknownOutcomeIsNeverRetried(t *testing.T) {
	for _, fault := range []string{"lost-reservation", "lost-collection"} {
		t.Run(fault, func(t *testing.T) {
			s, journal, n, _ := processWireFixture(t)
			switch fault {
			case "lost-reservation":
				journal.reserveFail = true
				connectorExactOutcome(t, "first", connectorMutationInvoke(t, s, "computer.process.start", "wire-process", processWireStart(t, s)),
					envelope.Outcome{
						Status: "unknown",
						Code:   "PROCESS_RESERVATION_UNKNOWN",
					})
				journal.reserveFail = false
			case "lost-collection":
				processWireStarted(t, s)
				n.completionErr = errors.New("controlled lost completion notification")
				done := processCollectionDone(s, "wire-process")
				close(n.completed)
				awaitProcessCollectionDone(t, done)
			}
			reserves, spawns := journal.reserves, n.spawns
			connectorExactOutcome(t, "retry", connectorMutationInvoke(t, s, "computer.process.start", "wire-process", processWireStart(t, s)),
				envelope.Outcome{
					Status: "unknown",
					Code:   "PROCESS_OUTCOME_UNKNOWN",
				})
			// The collector of an entered Start settles it first; until then a
			// read of a start without a child is refused as a handle mismatch.
			awaitProcessCollection(t, s, "wire-process")
			connectorExactOutcome(t, "read", connectorMutationInvoke(t, s, "computer.process.read", "", processWireRead(t, s)),
				envelope.Outcome{
					Status: "unknown",
					Code:   "PROCESS_OUTCOME_UNKNOWN",
				})
			if journal.reserves != reserves || n.spawns != spawns || n.reads != 0 || ledgerSize(s.mutations()) != 1 {
				t.Fatal("unknown outcome was retried", journal.reserves, n.spawns, n.reads)
			}
			if s.Commands().DrainProcesses(context.Background()) == nil || s.mutations().freezeForRetirement() == nil {
				t.Fatal("unknown outcome retired")
			}
		})
	}
}

// processWireBytes encodes an outcome as the desktop server does
// (pkg/server/server.go) for this fixture's peer context.
func processWireBytes(t *testing.T, operation string, out *envelope.Outcome) string {
	t.Helper()
	optional := func(v string) *string {
		if v == "" {
			return nil
		}
		return &v
	}
	encoded, err := json.Marshal(wire.Outcome{
		Status:    out.Status,
		RequestId: "request",
		Context: wire.Context{
			ProfileId:         "profile",
			BackendGeneration: "generation",
		},
		OperationId:         optional(operation),
		Data:                out.Data,
		Code:                optional(out.Code),
		NativeRefusalReason: optional(out.NativeRefusalReason),
		RefusalReason:       optional(out.RefusalReason),
	})
	if err != nil || wire.Validate("Outcome", encoded) != nil {
		t.Fatalf("invalid wire outcome %s: %v", encoded, err)
	}
	return string(encoded)
}

// processWireLease is an admitted READ lease with one fault the live access
// owner never shows: a snapshot that never inspects, or a malformed binding.
type processWireLease struct {
	capabilityport.Execution
	skip    bool
	session string
}

func (l processWireLease) Binding() authority.Binding {
	b := l.Execution.Binding()
	if l.session != "" {
		b.SessionID = l.session
	}
	return b
}

func (l processWireLease) WithSnapshot(ctx context.Context, params repoport.WithSnapshotParams) error {
	participant := params.ParticipantID
	inspect := params.Inspect

	if l.skip {
		return nil
	}
	return l.Execution.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: participant,
		Inspect:       inspect,
	})
}

// A process Failure from a process constructor or the read guard keeps the
// exact wire bytes the boot path wrote before the move (e41787a4). There the
// constructors' Failures and the guard's fence reached connectorProcessOutcome
// raw, and the guard's PROCESS_UNAVAILABLE as a contract refusal; either way a
// refused Failure was reported refused and an Unknown one unknown, with its
// code and no native reason. NewRetainedObserver's PROCESS_INPUT_INVALID and
// the guard's PROCESS_UNAVAILABLE need a lease fault the live access owner
// never shows, so those two go through the cold read and the socket's own
// outcome mapper.
func TestConnectorProcessWireConstructorFailureBytes(t *testing.T) {
	peer := `"context":{"profileId":"profile","backendGeneration":"generation"}`
	t.Run("new-for-connector", func(t *testing.T) {
		s, journal, n, _ := processWireFixture(t)
		// The seal passes the shell's scope check but not the engine's.
		n.seal.RootIdentity.Device = ""
		out := connectorMutationInvoke(t, s, "computer.process.start", "start-op", processWireStart(t, s))
		want := `{"status":"refused","requestId":"request",` + peer + `,"operationId":"start-op","code":"PROCESS_INPUT_INVALID"}`
		if got := processWireBytes(t, "start-op", out); got != want {
			t.Fatalf("wire bytes\n got %s\nwant %s", got, want)
		}
		if !operationClaimed(s.root, "start-op") || journal.reserves != 0 || n.spawns != 0 {
			t.Fatal("constructor refusal reached an effect", journal.reserves, n.spawns)
		}
	})
	t.Run("guard-check-fence", func(t *testing.T) {
		original := lostPublicationAttempt(t)
		s, store, _, _, request := storedProcessFixture(t)
		// An original owner that appears during the cold load fences the
		// guard's second check.
		store.after = func() {
			endAttempt(commandsLedger(s.mutations()), "process-operation", original, ledger.Outcome{})
		}
		in := wire.ComputerConnectorProcessRead{
			Execution:    connectorEndpointOf(t, s).current(t).Execution,
			CallId:       "read-call",
			OperationId:  "process-operation",
			Handle:       request.Handle,
			StdoutOffset: "0",
			StderrOffset: "0",
		}
		out := connectorMutationInvoke(t, s, "computer.process.read", "", in)
		want := `{"status":"unknown","requestId":"request",` + peer + `,"code":"PROCESS_OUTCOME_UNKNOWN"}`
		if got := processWireBytes(t, "", out); got != want || store.loads != 1 {
			t.Fatalf("wire bytes\n got %s\nwant %s (loads %d)", got, want, store.loads)
		}
	})
	for _, tc := range []struct {
		name  string
		lease processWireLease
		want  string
		loads int
	}{
		{
			name:  "guard-check-uninspected",
			lease: processWireLease{skip: true},
			want:  `{"status":"refused","requestId":"request",` + peer + `,"code":"PROCESS_UNAVAILABLE"}`,
		},
		{
			name:  "new-retained-observer",
			lease: processWireLease{session: "bad session"},
			want:  `{"status":"refused","requestId":"request",` + peer + `,"code":"PROCESS_INPUT_INVALID"}`,
			loads: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, store, physical, current, request := storedProcessFixture(t)
			slot := *current
			tc.lease.Execution = current.lease
			slot.lease = tc.lease
			_, err := readStoredFixture(s, &slot, physical, request)
			out := processrpc.ProcessOutcome(err)
			if got := processWireBytes(t, "", out); got != tc.want || store.loads != tc.loads || physical.reads != 0 {
				t.Fatalf("wire bytes\n got %s\nwant %s (loads %d, reads %d)", got, tc.want, store.loads, physical.reads)
			}
		})
	}
}

type shellDouble func(context.Context, capabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error)

func (s shellDouble) Select(ctx context.Context, params capabilityport.SelectShellParams) (*capabilityport.SelectShellResult, error) {
	prepared, workspace, err := s(ctx, params.Execution, params.Input)
	if err != nil {
		return nil, err
	}
	return &capabilityport.SelectShellResult{
		Prepared:  prepared,
		Workspace: workspace,
	}, nil
}
