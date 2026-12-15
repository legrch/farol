package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"path/filepath"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// Aggregate source fixture: real connector/execution/workspace policy, injected
// journal publication, endpoint and filesystem. No native/socket/MCP acceptance.
type connectorJournalFixture struct {
	*settingsStoreFixture
	publications, withdrawals int
	lost                      bool
	// preAdmitErr is a refusal the journal returns before it attempts Admit;
	// readbackErr is a failure after Admit already committed the participant.
	preAdmitErr, readbackErr error
}

func (j *connectorJournalFixture) PublishConnector(ctx context.Context, in port.ConnectorLaunch) (port.ConnectorPublication, error) {
	j.publications++
	if j.preAdmitErr != nil {
		return port.ConnectorPublication{}, j.preAdmitErr
	}
	p, err := j.Admit(ctx, j.revision, in.Admission, in.Participant)
	if err != nil {
		return port.ConnectorPublication{}, err
	}
	if j.readbackErr != nil {
		return port.ConnectorPublication{}, j.readbackErr
	}
	if j.lost {
		return port.ConnectorPublication{}, errors.New("lost publication response")
	}
	return port.ConnectorPublication{Revision: j.revision, OriginalPublished: true, Participant: p.Clone(), Approval: j.approval.Clone()}, nil
}
func (j *connectorJournalFixture) WithdrawConnector(_ context.Context, id string) error {
	j.withdrawals++
	j.RevokeParticipant(id)
	return nil
}

type connectorEndpointFixture struct {
	value      wire.ComputerConnectorEndpoint
	methods    map[string]desktop.Method
	closes     int
	fail       bool
	closing    chan struct{}
	release    chan struct{}
	published  []byte
	publishErr error
}

func (e *connectorEndpointFixture) PublishLaunch(_ context.Context, data []byte) (string, string, error) {
	e.published = append([]byte(nil), data...)
	digest := sha256.Sum256(data)
	return filepath.Join(filepath.Dir(e.value.SocketPath), "computer-go-launch.json"), hex.EncodeToString(digest[:]), e.publishErr
}

func TestComputerConnectorPublishesExactLaunchBeforeHostReply(t *testing.T) {
	for _, lost := range []bool{false, true} {
		s, _, _, endpoint, input := newConnectorFixture(t)
		challenge, root := strings.Repeat("c", 64), "/private/tmp/lifecycle"
		input.ChallengeSha256, input.LifecycleRoot = &challenge, &root
		if lost {
			endpoint.publishErr = errors.New("publication acknowledgement lost")
		}
		out, err := s.Open(context.Background(), "open", input)
		if len(endpoint.published) == 0 {
			t.Fatal("no original launch publication")
		}
		if lost {
			if err == nil || out != nil {
				t.Fatal("unknown launch publication exposed")
			}
			if s.Shutdown() == nil {
				t.Fatal("shutdown upgraded unknown startup")
			}
			continue
		}
		if err != nil || out == nil || out.LaunchFile == nil || out.LaunchSha256 == nil {
			t.Fatal("missing exact launch receipt", err)
		}
		hash := sha256.Sum256(endpoint.published)
		if *out.LaunchSha256 != hex.EncodeToString(hash[:]) {
			t.Fatal("crossed launch hash")
		}
		var contract struct {
			Schema        string                       `json:"schema"`
			Opened        wire.ComputerConnectorOpened `json:"opened"`
			LifecycleRoot string                       `json:"lifecycleRoot"`
			Challenge     string                       `json:"challengeSha256"`
		}
		if json.Unmarshal(endpoint.published, &contract) != nil || contract.Schema != "farol-go-connector/1" || contract.LifecycleRoot != root || contract.Challenge != challenge || contract.Opened.Endpoint != out.Endpoint || contract.Opened.Execution != out.Execution || contract.Opened.LaunchFile != nil {
			t.Fatal("crossed private launch envelope")
		}
	}
}

func (e *connectorEndpointFixture) Endpoint() connectordomain.Endpoint {
	return connectordesktop.EndpointFromWire(e.value)
}
func (e *connectorEndpointFixture) Close(context.Context) error {
	e.closes++
	if e.closing != nil {
		close(e.closing)
		<-e.release
	}
	if e.fail {
		return errors.New("unsettled endpoint")
	}
	return nil
}
func newConnectorFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *settingsNativeFixture, *connectorEndpointFixture, wire.ComputerConnectorOpen) {
	t.Helper()
	root, store, native, request := settingsFixture(t)
	store.PutApproval(store.approval)
	j := &connectorJournalFixture{settingsStoreFixture: store}
	e := &connectorEndpointFixture{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := newComputerConnector(ctx, root, j, store.clock, func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		e.value = wire.ComputerConnectorEndpoint{Binding: b, SocketPath: "/private/tmp/fixture.sock", Token: strings.Repeat("a", 64)}
		e.methods = methods
		return e, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, j, native, e, wire.ComputerConnectorOpen{Publication: request.Publication, RuntimeId: "runtime", ConnectorGeneration: "9007199254740993", LaunchDigest: strings.Repeat("b", 64)}
}
func connectorListFixture(t *testing.T, s *computerConnector, out *wire.ComputerConnectorOpened) *desktop.Outcome {
	t.Helper()
	e := out.Execution
	in := wire.ComputerListRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "list", WorkspaceId: "work", RelativePath: "."}
	return computerInvoke(t, s.current.route.Methods(s.root.peer)["computer.workspace.list"], in)
}
func TestComputerConnectorUsesSameOwnerWithoutChat(t *testing.T) {
	s, j, native, endpoint, in := newConnectorFixture(t)
	out, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	if out.Endpoint.Binding.ConnectorGeneration != in.ConnectorGeneration || out.AdmissionOperationId != "open" || j.publications != 1 {
		t.Fatal("crossed admission")
	}
	route := s.current.route
	if value := connectorListFixture(t, s, out); value.Status != "ok" || native.calls != 1 {
		t.Fatal("list did not reach selected owner", value)
	}
	if _, err := s.current.owner.Reconnect(context.Background()); err != nil || s.current.route != route {
		t.Fatal("reconnect replaced route", err)
	}
	if _, err := s.Open(context.Background(), "duplicate", in); err == nil || j.publications != 1 {
		t.Fatal("second owner admitted")
	}
	if s.root.chat != nil || s.root.readFacade != nil || len(s.root.tasks) != 0 || len(s.root.turns) != 0 {
		t.Fatal("fabricated Chat/Task")
	}
	closed, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding})
	if err != nil || !closed.Closed || endpoint.closes != 1 || j.withdrawals != 1 || s.current != nil {
		t.Fatal("unsettled close", err)
	}
	if err := s.Shutdown(); err != nil || endpoint.closes != 1 || j.withdrawals != 1 {
		t.Fatal("shutdown replayed")
	}
}
func TestComputerConnectorRejectsLateAuthorityAndLostPublication(t *testing.T) {
	for _, mode := range []string{"before", "during", "disclosure", "lost", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			s, j, native, _, in := newConnectorFixture(t)
			switch mode {
			case "before":
				s.root.guard.deactivate()
			case "during":
				j.afterAdmit = func() { s.root.guard.deactivate() }
			case "disclosure":
				native.after = func() { s.root.guard.deactivate() }
			case "lost":
				j.lost = true
			case "foreign":
				in.Publication.ApprovalDigest = strings.Repeat("c", 64)
			}
			out, err := s.Open(context.Background(), "open", in)
			if mode == "disclosure" {
				if err != nil {
					t.Fatal(err)
				}
				if value := connectorListFixture(t, s, out); value.Status == "ok" {
					t.Fatal("stale disclosure")
				}
				return
			}
			if err == nil || out != nil {
				t.Fatal("invalid publication exposed endpoint")
			}
			if (mode == "before" || mode == "foreign") && j.publications != 0 {
				t.Fatal("invalid publication caused IO")
			}
			if mode == "lost" {
				if _, err = s.Open(context.Background(), "retry", in); err == nil || j.publications != 1 {
					t.Fatal("lost publication retried")
				}
				if err = s.Shutdown(); err == nil {
					t.Fatal("unknown startup promoted to clean shutdown")
				}
			}
		})
	}
}
func TestComputerConnectorCloseFailureRetainsFenceAndNeverRetries(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	out, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	endpoint.fail = true
	if _, err = s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding}); err == nil {
		t.Fatal("unknown close accepted")
	}
	if _, err = s.current.owner.Reconnect(context.Background()); err == nil {
		t.Fatal("close retained positive authority")
	}
	if err = s.Shutdown(); err == nil || endpoint.closes != 1 || j.withdrawals != 1 {
		t.Fatal("shutdown replayed unknown close")
	}
	if _, err = s.Open(context.Background(), "new", in); err == nil {
		t.Fatal("unknown slot replaced")
	}
}

func TestComputerConnectorShutdownBoundsBusyStart(t *testing.T) {
	s, _, _, endpoint, in := newConnectorFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	s.start = func(_ context.Context, b wire.ComputerConnectorBinding, _ map[string]desktop.Method) (connectorEndpoint, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: b, SocketPath: "/private/tmp/fixture.sock", Token: strings.Repeat("a", 64)}
		close(entered)
		<-release
		return endpoint, nil
	}
	done := make(chan error, 1)
	go func() {
		out, err := s.Open(context.Background(), "open", in)
		if out != nil {
			err = errors.New("late endpoint exposed")
		}
		done <- err
	}()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := s.shutdown(ctx); err == nil {
		t.Fatal("busy startup reported settled")
	}
	close(release)
	if err := <-done; err == nil || err.Error() == "late endpoint exposed" {
		t.Fatal("late start regained positive authority", err)
	}
	if err := s.Shutdown(); err == nil {
		t.Fatal("late unknown startup promoted to clean")
	}
}
func TestComputerConnectorRuntimeWithdrawsIngressBeforeDrain(t *testing.T) {
	s, _, _, endpoint, in := newConnectorFixture(t)
	out, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	s.root.guard.mu.Lock()
	s.root.guard.active = true
	previous := s.root.guard.revision
	s.root.guard.mu.Unlock()
	endpoint.closing = make(chan struct{})
	endpoint.release = make(chan struct{})
	runtime := &NativeRuntime{ingress: s.root, connector: s, cancel: s.cancel}
	done := make(chan error, 1)
	go func() { done <- runtime.Close() }()
	<-endpoint.closing
	s.root.guard.mu.Lock()
	negative := !s.root.guard.active && s.root.guard.revision > previous
	s.root.guard.mu.Unlock()
	if !negative {
		close(endpoint.release)
		<-done
		t.Fatal("ingress retained positive fence during drain")
	}
	e := out.Execution
	body, _ := json.Marshal(wire.ComputerListRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "during-close", WorkspaceId: "work", RelativePath: "."})
	value, requestErr := s.current.route.Methods(s.root.peer)["computer.workspace.list"].Handle(context.Background(), desktop.Request{RequestID: "during-close", Body: body})
	if requestErr == nil && value != nil && value.Status == "ok" {
		close(endpoint.release)
		<-done
		t.Fatal("draining runtime disclosed data")
	}
	close(endpoint.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// Open attempts are bounded by a recent window, not by the backend lifetime:
// sequential Open/Close cycles keep working, while a burst inside one window is
// still refused before any operation claim or publication IO.
func TestComputerConnectorOpenBoundsRecentAttemptsNotLifetime(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	clock := s.clock.(*computerClockFixture)
	cycle := func(i int) error {
		out, err := s.Open(context.Background(), fmt.Sprintf("open-%d", i), in)
		if err != nil {
			return err
		}
		if _, err = s.Close(context.Background(), fmt.Sprintf("close-%d", i), wire.ComputerConnectorClose{Binding: out.Endpoint.Binding}); err != nil {
			t.Fatalf("close %d: %v", i, err)
		}
		return nil
	}
	const cycles = 3 * connectorOpenBurst
	for i := range cycles {
		clock.now = clock.now.Add(connectorOpenWindow / connectorOpenBurst)
		if err := cycle(i); err != nil {
			t.Fatalf("open %d after %d earlier cycles: %v", i, i, err)
		}
	}
	if j.publications != cycles || endpoint.closes != cycles || j.withdrawals != cycles {
		t.Fatalf("publications=%d closes=%d withdrawals=%d", j.publications, endpoint.closes, j.withdrawals)
	}
	// A burst: the window's full allowance succeeds, the next attempt is refused
	// before it claims its operation ID or publishes anything.
	clock.now = clock.now.Add(connectorOpenWindow)
	for i := range connectorOpenBurst {
		if err := cycle(cycles + i); err != nil {
			t.Fatalf("burst open %d: %v", i, err)
		}
	}
	publications := j.publications
	if _, err := s.Open(context.Background(), "storm", in); err == nil || j.publications != publications || s.root.used.State("storm") != fence.Absent || s.current != nil {
		t.Fatal("burst beyond the window allowance admitted an Open", err)
	}
	clock.now = clock.now.Add(connectorOpenWindow)
	if err := cycle(cycles + connectorOpenBurst); err != nil {
		t.Fatal("Open refused after the window passed", err)
	}
}

// Characterization of the connector's single admission (effects) gate. It pins
// what every operation that reads the current slot does while another operation
// holds the gate, so a later move of that gate must preserve it.
type connectorGateResult struct {
	out *desktop.Outcome
	err error
}

func connectorGateCall(ctx context.Context, method desktop.Method, operation string, body any) <-chan connectorGateResult {
	done := make(chan connectorGateResult, 1)
	go func() {
		raw, err := json.Marshal(body)
		if err != nil {
			done <- connectorGateResult{err: err}
			return
		}
		out, err := method.Handle(ctx, desktop.Request{RequestID: "gate-" + operation, OperationID: operation, Body: raw})
		done <- connectorGateResult{out: out, err: err}
	}()
	return done
}

// connectorGateWaits fails if the call completed while the gate was held. The
// window is bounded and only a premature completion can fail the test.
func connectorGateWaits(t *testing.T, name string, done <-chan connectorGateResult) {
	t.Helper()
	select {
	case r := <-done:
		t.Fatalf("%s passed the held admission: %+v %v", name, r.out, r.err)
	case <-time.After(100 * time.Millisecond):
	}
}

func connectorGateResultOf(t *testing.T, name string, done <-chan connectorGateResult) connectorGateResult {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(10 * time.Second):
		t.Fatalf("%s did not finish", name)
	}
	return connectorGateResult{}
}

// A refused gate entry is not an Outcome: the registered method returns no
// outcome and the classified store-unavailable failure, which the server reports
// as status "unknown", code "owner_outcome_unknown".
func connectorGateRequireUnavailable(t *testing.T, name string, r connectorGateResult) {
	t.Helper()
	var failure *workspacect.Failure
	if r.out != nil || !errors.As(r.err, &failure) || failure.Code != "COMPUTER_AUTHORITY_STORE_UNAVAILABLE" || failure.Source != "authority-store" || failure.Retry != "never" {
		t.Fatalf("%s: outcome %+v err %v, want the store-unavailable failure and no outcome", name, r.out, r.err)
	}
}

func connectorGateRequireOK(t *testing.T, name string, r connectorGateResult) {
	t.Helper()
	if r.err != nil || r.out == nil || r.out.Status != "ok" {
		t.Fatalf("%s: outcome %+v err %v", name, r.out, r.err)
	}
}

func TestComputerConnectorAdmissionSerializesEveryCurrentSlotOperation(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	opened, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	methods := s.Methods()
	binding := opened.Endpoint.Binding
	type operation struct {
		name, method, id string
		body             any
	}
	health := operation{"health", "computer.connector.health", "", wire.ComputerConnectorHealthRequest{Binding: binding, ExpectedInstanceId: binding.RuntimeId}}
	polling := operation{"polling", "computer.connector.polling", "", wire.ComputerConnectorPollingRequest{Binding: binding}}
	reopen := operation{"second open", "computer.connector.open", "open-again", in}
	closing := operation{"close", "computer.connector.close", "close", wire.ComputerConnectorClose{Binding: binding}}
	hold := func() {
		t.Helper()
		if err := s.enter(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// A waiter whose context ends while the gate is held returns the same
	// refusal as an ended context: unavailable, with no effect on the slot.
	for _, op := range []operation{health, polling, reopen, closing} {
		hold()
		ctx, cancel := context.WithCancel(context.Background())
		done := connectorGateCall(ctx, methods[op.method], op.id, op.body)
		connectorGateWaits(t, op.name, done)
		cancel()
		connectorGateRequireUnavailable(t, op.name, connectorGateResultOf(t, op.name, done))
		<-s.effects
		if s.current == nil || s.current.closing || endpoint.closes != 0 || j.withdrawals != 0 || j.publications != 1 {
			t.Fatalf("%s changed the slot while refused", op.name)
		}
	}
	// With a live context each waiter proceeds after release, in this order.
	for _, op := range []operation{health, polling} {
		hold()
		done := connectorGateCall(context.Background(), methods[op.method], op.id, op.body)
		connectorGateWaits(t, op.name, done)
		<-s.effects
		connectorGateRequireOK(t, op.name, connectorGateResultOf(t, op.name, done))
	}
	hold()
	done := connectorGateCall(context.Background(), methods[closing.method], closing.id, closing.body)
	connectorGateWaits(t, closing.name, done)
	<-s.effects
	connectorGateRequireOK(t, closing.name, connectorGateResultOf(t, closing.name, done))
	if s.current != nil || endpoint.closes != 1 {
		t.Fatal("close after release left the slot")
	}
	hold()
	done = connectorGateCall(context.Background(), methods[reopen.method], reopen.id, reopen.body)
	connectorGateWaits(t, reopen.name, done)
	<-s.effects
	connectorGateRequireOK(t, reopen.name, connectorGateResultOf(t, reopen.name, done))
	if s.current == nil || j.publications != 2 {
		t.Fatal("second open after release did not publish")
	}
}

// Characterization of the start window: the connector endpoint may begin
// accepting inside start, before Open assigns slot.opened. Every handler the
// endpoint receives that reads slot.opened does so only after entering the
// admission gate Open holds for its whole duration, so a request that arrives in
// the window waits for Open (or ends with its context) and never sees a
// half-built slot. This test calls those handlers from inside start, both
// synchronously and from goroutines, and relies on the race detector.
func TestComputerConnectorStartWindowHandlersNeverSeeAHalfBuiltSlot(t *testing.T) {
	s, access, _, endpoint, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	s.root.publication.approval = access.approval.Clone()
	deps, _, _ := chatMutationDependencies()
	var err error
	if s.mutations, err = settingsMutationIngress(s.root, deps); err != nil {
		t.Fatal(err)
	}
	s.processes = func(context.Context, *execution.Lease, connectorShellRequest) (processsvc.Prepared, processsvc.ObservationWorkspace, error) {
		return nil, nil, errors.New("start window must never reach shell selection")
	}
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	probe := wire.ComputerConnectorExecution{OwnerId: "owner", SessionId: id(1), TaskId: id(2), TaskEpoch: "1", ParticipantId: id(3), TurnId: id(4), Generation: "1"}
	digest := strings.Repeat("d", 64)
	type probeCall struct {
		operation string
		body      any
	}
	probes := map[string]probeCall{
		"computer.workspace.write":         {id(10), wire.ComputerConnectorWrite{Execution: probe, CallId: "call", WorkspaceId: "work", RelativePath: "note.md", Content: "x"}},
		"computer.workspace.edit":          {id(11), wire.ComputerConnectorEdit{Execution: probe, CallId: "call", WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: digest, Edits: []wire.ComputerTextEdit{{OldText: "a", NewText: "b"}}}},
		"computer.workspace.remove":        {id(12), wire.ComputerConnectorRemove{Execution: probe, CallId: "call", WorkspaceId: "work", RelativePath: "note.md", ExpectedSHA256: digest}},
		"computer.workspace.mutation.read": {"", wire.ComputerConnectorMutationRead{Execution: probe, CallId: "call", WorkspaceId: "work", RelativePath: "note.md", OperationId: id(10)}},
		"computer.process.start":           {id(13), wire.ComputerConnectorProcessStart{Execution: probe, CallId: "call", WorkspaceId: "work", RelativeCwd: ".", Command: "probe"}},
		"computer.process.read":            {"", wire.ComputerConnectorProcessRead{Execution: probe, CallId: "call", OperationId: id(13), Handle: "handle", StdoutOffset: "0", StderrOffset: "0"}},
		"computer.process.cancel":          {id(14), wire.ComputerConnectorProcessCancel{Execution: probe, CallId: "call", OperationId: id(13), Handle: "handle"}},
		"computer.connector.verification":  {"", wire.ComputerConnectorVerificationQuery{Binding: wire.ComputerConnectorBinding{BuildId: BuildID, ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "runtime", ConnectorGeneration: in.ConnectorGeneration}}},
	}
	call := func(ctx context.Context, method desktop.Method, p probeCall) connectorGateResult {
		raw, err := json.Marshal(p.body)
		if err != nil {
			t.Error(err)
			return connectorGateResult{}
		}
		out, err := method.Handle(ctx, desktop.Request{RequestID: "window", OperationID: p.operation, Body: raw})
		return connectorGateResult{out: out, err: err}
	}
	synchronous := map[string]connectorGateResult{}
	asynchronous := make(chan struct {
		name   string
		result connectorGateResult
	}, len(probes))
	started := 0
	s.start = func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		if len(s.effects) != 1 {
			t.Error("Open does not hold the admission gate while start runs")
		}
		for name, method := range methods {
			if method.Concurrent {
				if _, ok := probes[name]; !ok {
					t.Errorf("Concurrent handler %s is not probed", name)
				}
			}
		}
		for name, p := range probes {
			method, ok := methods[name]
			if !ok || method.Handle == nil {
				t.Errorf("start did not receive %s", name)
				continue
			}
			if name != "computer.connector.verification" && !method.Concurrent {
				t.Errorf("%s is no longer Concurrent", name)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
			synchronous[name] = call(ctx, method, p)
			cancel()
			started++
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				asynchronous <- struct {
					name   string
					result connectorGateResult
				}{name, call(ctx, method, p)}
			}()
		}
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: b, SocketPath: "/private/tmp/fixture.sock", Token: strings.Repeat("a", 64)}
		endpoint.methods = methods
		return endpoint, nil
	}
	if _, err := s.Open(context.Background(), "open", in); err != nil {
		t.Fatal(err)
	}
	if started != len(probes) || len(synchronous) != len(probes) {
		t.Fatalf("probed %d of %d handlers", started, len(probes))
	}
	// While Open holds the gate a call ends with its context. The same request
	// that entered the gate after Open saw the finished slot: the verification
	// query, whose binding equals the opened one, is answered.
	const (
		storeRefused   = "outcome refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
		processUnknown = "outcome unknown PROCESS_OUTCOME_UNKNOWN"
	)
	inStart := map[string]string{
		"computer.workspace.write": storeRefused, "computer.workspace.edit": storeRefused, "computer.workspace.remove": storeRefused,
		"computer.workspace.mutation.read": storeRefused, "computer.connector.verification": storeRefused,
		"computer.process.start": processUnknown, "computer.process.read": processUnknown, "computer.process.cancel": processUnknown,
	}
	afterOpen := map[string]string{}
	for name, class := range inStart {
		afterOpen[name] = class
	}
	afterOpen["computer.connector.verification"] = "outcome ok "
	for name, got := range synchronous {
		if class := connectorGateClass(got); class != inStart[name] {
			t.Errorf("in-start %s: %s, want %s", name, class, inStart[name])
		}
	}
	for range probes {
		select {
		case got := <-asynchronous:
			// The same request after Open is the baseline: a goroutine that
			// entered after Open sees the finished slot, never a partial one.
			after := call(context.Background(), endpoint.methods[got.name], probes[got.name])
			if class := connectorGateClass(got.result); class != afterOpen[got.name] {
				t.Errorf("window %s: %s, want %s", got.name, class, afterOpen[got.name])
			}
			if class := connectorGateClass(after); class != afterOpen[got.name] {
				t.Errorf("after open %s: %s, want %s", got.name, class, afterOpen[got.name])
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a start-window handler never finished")
		}
	}
}

func connectorGateClass(r connectorGateResult) string {
	var failure *workspacect.Failure
	switch {
	case r.out == nil && errors.As(r.err, &failure):
		return "failure " + failure.Code
	case r.out != nil && r.err == nil:
		return "outcome " + r.out.Status + " " + r.out.Code
	}
	return fmt.Sprintf("other %+v %v", r.out, r.err)
}

// The original-close acknowledgement digest crosses the wire: a later stop
// verification compares it byte for byte. The expected values below are golden
// values taken from main 17c02f23; a move of the connector must not change them.
func TestComputerConnectorOriginalCloseAcknowledgementDigestIsGolden(t *testing.T) {
	previous := BuildID
	BuildID = "golden-build"
	t.Cleanup(func() { BuildID = previous })
	for _, test := range []struct {
		name, body, digest string
		open               func(*testing.T) *computerConnector
	}{
		{"no ledger", `{"recovery":"unavailable","binding":{"buildId":"golden-build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"closed":true}`,
			"c3c10baf8cf853549fc54390c7d3b69da0dce61d1a8b11f2abfb9e6483cffe41", func(t *testing.T) *computerConnector {
				s, _, _, _, in := newConnectorFixture(t)
				if _, err := s.Open(context.Background(), "open", in); err != nil {
					t.Fatal(err)
				}
				return s
			}},
		{"settled ledger", `{"recovery":"settled","binding":{"buildId":"golden-build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"closed":true}`,
			"810211d797c9419fea5e47a75f5c0fdaca80a89b27124cec52b9d592d39444e1", func(t *testing.T) *computerConnector {
				s, _, _, _, _ := connectorMutationFixture(t)
				return s
			}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := test.open(t)
			closed, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: connectordesktop.BindingToWire(s.current.opened.Endpoint.Binding)})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(closed)
			if err != nil || string(raw) != test.body {
				t.Fatalf("close acknowledgement bytes changed: %s %v", raw, err)
			}
			if s.closedDigest != test.digest {
				t.Fatalf("close acknowledgement digest changed: %s", s.closedDigest)
			}
			// The original stop parent is admitted elsewhere; set it directly so
			// the comparison itself is pinned against the golden literal.
			s.closedParentID = "parent"
			if err := s.VerifyOriginalClose(context.Background(), "parent", "close", test.digest, "backend", "runtime"); err != nil {
				t.Fatal("golden digest not accepted", err)
			}
			flipped := []byte(test.digest)
			flipped[0] ^= 1
			if err := s.VerifyOriginalClose(context.Background(), "parent", "close", string(flipped), "backend", "runtime"); err == nil {
				t.Fatal("altered digest accepted")
			}
		})
	}
}
