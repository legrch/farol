package boot

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/execution"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	"github.com/legrch/farol/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	mutationstate "github.com/legrch/farol/modules/computer/domain/mutation"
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
	// onPublish observes the exact launch the connector publishes.
	onPublish func(port.ConnectorLaunch)
}

func (j *connectorJournalFixture) PublishConnector(ctx context.Context, in port.ConnectorLaunch) (port.ConnectorPublication, error) {
	j.publications++
	if j.onPublish != nil {
		j.onPublish(in)
	}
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

// connectorGateQueue starts a call and returns only once that specific call is
// blocked in the admission: the number of goroutines blocked in the gate's
// select (counted from the goroutine stacks) must rise by exactly one. A call
// that completes instead failed to wait. After the barrier a short window
// still checks that the call has not completed.
func connectorGateQueue(t *testing.T, name string, start func() <-chan connectorGateResult) <-chan connectorGateResult {
	t.Helper()
	base := connectorGateCount()
	done := start()
	deadline := time.Now().Add(10 * time.Second)
	for connectorGateCount() != base+1 {
		select {
		case r := <-done:
			t.Fatalf("%s passed the held admission: %+v %v", name, r.out, r.err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never blocked in the admission (blocked: %d, before: %d)", name, connectorGateCount(), base)
		}
		runtime.Gosched()
	}
	select {
	case r := <-done:
		t.Fatalf("%s passed the held admission: %+v %v", name, r.out, r.err)
	case <-time.After(20 * time.Millisecond):
	}
	return done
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
	s, j, native, endpoint, in := newConnectorFixture(t)
	challenge := sha256.Sum256([]byte("visible-challenge"))
	in.ChallengeSha256 = new(string)
	*in.ChallengeSha256 = hex.EncodeToString(challenge[:])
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
		done := connectorGateQueue(t, op.name, func() <-chan connectorGateResult { return connectorGateCall(ctx, methods[op.method], op.id, op.body) })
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
		done := connectorGateQueue(t, op.name, func() <-chan connectorGateResult {
			return connectorGateCall(context.Background(), methods[op.method], op.id, op.body)
		})
		<-s.effects
		connectorGateRequireOK(t, op.name, connectorGateResultOf(t, op.name, done))
	}
	// The remaining entry points that read the current slot. A cancelled waiter
	// returns the refusal its method gives for an ended context and changes
	// nothing; with a live context it completes after release.
	state := func() string {
		verified, _ := s.current.owner.CurrentVerification(context.Background())
		return fmt.Sprint(s.current, s.current.closing, s.closed, s.closedDigest, endpoint.closes, j.publications, j.withdrawals, native.calls, verified != nil)
	}
	handler := func(method desktop.Method, operation string, body any) func(context.Context) connectorGateResult {
		return func(ctx context.Context) connectorGateResult {
			raw, err := json.Marshal(body)
			if err != nil {
				return connectorGateResult{err: err}
			}
			out, err := method.Handle(ctx, desktop.Request{RequestID: "gate", OperationID: operation, Body: raw})
			return connectorGateResult{out: out, err: err}
		}
	}
	const (
		refusedUnavailable = "outcome refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
		failedUnavailable  = "failure COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
		succeeded          = "outcome ok "
	)
	connectorGateExercise(t, s, "host verification observation", state, handler(methods["computer.connector.verification"], "", wire.ComputerConnectorVerificationQuery{Binding: binding}), refusedUnavailable, succeeded)
	connectorGateExercise(t, s, "verification", state, handler(endpoint.methods["computer.connector.verify"], "", wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "gate-call"}), refusedUnavailable, succeeded)
	stop := func(ctx context.Context) connectorGateResult {
		_, err := s.CurrentStopBinding(ctx)
		return connectorGateErr(err)
	}
	connectorGateExercise(t, s, "current stop binding", state, stop, failedUnavailable, succeeded)
	hold()
	done := connectorGateQueue(t, closing.name, func() <-chan connectorGateResult {
		return connectorGateCall(context.Background(), methods[closing.method], closing.id, closing.body)
	})
	<-s.effects
	connectorGateRequireOK(t, closing.name, connectorGateResultOf(t, closing.name, done))
	if s.current != nil || endpoint.closes != 1 {
		t.Fatal("close after release left the slot")
	}
	// The original close acknowledgement is verifiable only with no current slot.
	s.closedParentID = "parent"
	verifyClose := func(ctx context.Context) connectorGateResult {
		return connectorGateErr(s.VerifyOriginalClose(ctx, "parent", "close", s.closedDigest, "backend", "runtime"))
	}
	closedState := func() string {
		return fmt.Sprint(s.current, s.closed, s.closedDigest, s.closedParentID, endpoint.closes, j.withdrawals)
	}
	connectorGateExercise(t, s, "original close verification", closedState, verifyClose, failedUnavailable, succeeded)
	hold()
	done = connectorGateQueue(t, reopen.name, func() <-chan connectorGateResult {
		return connectorGateCall(context.Background(), methods[reopen.method], reopen.id, reopen.body)
	})
	<-s.effects
	connectorGateRequireOK(t, reopen.name, connectorGateResultOf(t, reopen.name, done))
	if s.current == nil || j.publications != 2 {
		t.Fatal("second open after release did not publish")
	}
}

func connectorGateErr(err error) connectorGateResult {
	if err != nil {
		return connectorGateResult{err: err}
	}
	return connectorGateResult{out: &desktop.Outcome{Status: "ok"}}
}

// connectorGateExercise holds the admission, starts call, and requires it to
// wait. A call cancelled while it waits must answer wantCancelled and leave
// state() unchanged; the same call with a live context, started again under
// the held gate, must complete as wantOK after release.
func connectorGateExercise(t *testing.T, s *computerConnector, name string, state func() string, call func(context.Context) connectorGateResult, wantCancelled, wantOK string) {
	t.Helper()
	run := func(ctx context.Context) <-chan connectorGateResult {
		done := make(chan connectorGateResult, 1)
		go func() { done <- call(ctx) }()
		return done
	}
	before := state()
	if err := s.enter(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := connectorGateQueue(t, name, func() <-chan connectorGateResult { return run(ctx) })
	cancel()
	got := connectorGateResultOf(t, name, done)
	<-s.effects
	if class := connectorGateClass(got); class != wantCancelled {
		t.Fatalf("%s cancelled while waiting: %s, want %s", name, class, wantCancelled)
	}
	if after := state(); after != before {
		t.Fatalf("%s changed state while refused:\n%s\n%s", name, before, after)
	}
	if err := s.enter(context.Background()); err != nil {
		t.Fatal(err)
	}
	done = connectorGateQueue(t, name, func() <-chan connectorGateResult { return run(context.Background()) })
	<-s.effects
	if class := connectorGateClass(connectorGateResultOf(t, name, done)); class != wantOK {
		t.Fatalf("%s after release: %s, want %s", name, class, wantOK)
	}
}

func TestComputerConnectorAdmissionSerializesCatalogueVerification(t *testing.T) {
	s, _, native, endpoint, _ := emptyVerificationOpen(t)
	state := func() string {
		verified, _ := s.current.owner.CurrentVerification(context.Background())
		return fmt.Sprint(s.current, native.calls, verified != nil)
	}
	body, err := json.Marshal(wire.ComputerConnectorCatalogueVerify{Challenge: "visible-challenge", CallId: "gate-catalogue"})
	if err != nil {
		t.Fatal(err)
	}
	call := func(ctx context.Context) connectorGateResult {
		out, err := endpoint.methods["computer.connector.catalogueverify"].Handle(ctx, desktop.Request{RequestID: "gate", Body: body})
		return connectorGateResult{out: out, err: err}
	}
	connectorGateExercise(t, s, "catalogue verification", state, call, "outcome refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "outcome ok ")
}

// The connection-check entry points read and update the current slot's check
// expectation. Each is driven with a valid Status scope, in the order a real
// check uses them, and must wait for the admission, answer a cancelled waiter
// with the store-unavailable failure while changing nothing, and succeed after
// release.
func TestComputerConnectorAdmissionSerializesConnectionCheckEntryPoints(t *testing.T) {
	previous := BuildID
	BuildID = strings.Repeat("e", 64) // a connection-check scope carries the build as a digest
	t.Cleanup(func() { BuildID = previous })
	s, j, native, endpoint, in := newConnectorFixture(t)
	hash := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	challenge := hash("visible-challenge")
	in.ChallengeSha256 = &challenge
	opened, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := verificationInvoke(t, endpoint.methods["computer.connector.verify"], wire.ComputerConnectorVerify{Challenge: "visible-challenge", WorkspaceId: "work", CallId: "check-call"})
	verificationState(t, out, err)
	proof, err := s.current.owner.CurrentVerification(context.Background())
	if err != nil || proof == nil {
		t.Fatal("no verification proof", err)
	}
	raw, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	status, err := s.root.store.Status(context.Background())
	if err != nil || !status.ApprovalPresent {
		t.Fatal("no approval", err)
	}
	b := opened.Endpoint.Binding
	const parent, checkID = "check-parent", "11111111-1111-4111-8111-111111111111"
	scope := connectordomain.Scope{Mode: connectordomain.Status, ScopeDigest: hash("scope"), BuildID: b.BuildId, BackendGeneration: b.BackendGeneration, RuntimeID: b.RuntimeId,
		ConnectorGeneration: b.ConnectorGeneration, ComputerGeneration: strconv.FormatUint(status.Generation, 10), TunnelID: "tunnel", AppName: "app", WorkspaceID: "work",
		ChallengeDigest: challenge, AttachmentDigest: hash(string(raw)), CheckID: checkID, Model: "temporary-instant", PromptDigest: hash("prompt"), DocumentDigest: hash("document")}
	if !connectordomain.ValidScope(scope) {
		t.Fatal("fixture scope is not valid")
	}
	state := func() string {
		slot := s.current
		return fmt.Sprint(slot, slot.closing, slot.checkParentID, slot.expectedStatusCheckID, slot.statusCheckID, slot.statusSendRecorded, native.calls, j.publications, j.withdrawals, endpoint.closes)
	}
	const (
		failedUnavailable = "failure COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
		succeeded         = "outcome ok "
	)
	var confirmed string
	connectorGateExercise(t, s, "current connection check", state, func(ctx context.Context) connectorGateResult {
		_, err := s.CurrentConnectionCheck(ctx)
		return connectorGateErr(err)
	}, failedUnavailable, succeeded)
	connectorGateExercise(t, s, "arm original status check", state, func(ctx context.Context) connectorGateResult {
		return connectorGateErr(s.ArmOriginalStatusCheck(ctx, parent, checkID, scope))
	}, failedUnavailable, succeeded)
	if s.current.checkParentID != parent || s.current.expectedStatusCheckID != checkID {
		t.Fatal("check was not armed")
	}
	connectorGateExercise(t, s, "record original status send", state, func(ctx context.Context) connectorGateResult {
		return connectorGateErr(s.RecordOriginalStatusSend(ctx, parent, scope))
	}, failedUnavailable, succeeded)
	if !s.current.statusSendRecorded {
		t.Fatal("send was not recorded")
	}
	// The public status call acknowledges the armed check on the socket.
	query := wire.ComputerConnectorVerificationQuery{Binding: b, CheckId: &[]string{checkID}[0]}
	out, err = verificationInvoke(t, endpoint.methods["computer.connector.verification"], query)
	if got := verificationState(t, out, err); got.CheckId == nil || *got.CheckId != checkID {
		t.Fatal("status call did not acknowledge the check")
	}
	connectorGateExercise(t, s, "confirm original connection check", state, func(ctx context.Context) connectorGateResult {
		var err error
		confirmed, err = s.ConfirmOriginalConnectionCheck(ctx, parent, scope)
		return connectorGateErr(err)
	}, failedUnavailable, succeeded)
	if len(confirmed) != 64 {
		t.Fatal("no confirmation receipt", confirmed)
	}
	connectorGateExercise(t, s, "retire original connection check", state, func(ctx context.Context) connectorGateResult {
		return connectorGateErr(s.RetireOriginalConnectionCheck(ctx, parent, scope))
	}, failedUnavailable, succeeded)
	if s.current.checkParentID != "" || s.current.expectedStatusCheckID != "" {
		t.Fatal("check was not retired")
	}
}

// Shutdown cancels the lifetime first, so the slot is no longer current before
// it waits for the admission, and retires the slot only once the admission is
// free. A shutdown whose own context ends while waiting retires nothing.
func TestComputerConnectorShutdownCancelsLifetimeThenWaitsForAdmission(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	_, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	current := func() bool {
		var live bool
		guard := s.current.guard
		if err := guard.WithConnectorCurrent(context.Background(), guard.host, func(value bool) error { live = value; return nil }); err != nil {
			t.Fatal(err)
		}
		return live
	}
	if !current() || s.lifetime.Err() != nil {
		t.Fatal("fixture slot is not current")
	}
	retired := func() bool { return s.current == nil || endpoint.closes != 0 || j.withdrawals != 0 }
	for _, mode := range []string{"context ends", "admission freed"} {
		if err := s.enter(context.Background()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		done := connectorGateQueue(t, "shutdown "+mode, func() <-chan connectorGateResult {
			result := make(chan connectorGateResult, 1)
			go func() { result <- connectorGateErr(s.shutdown(ctx)) }()
			return result
		})
		// Blocked in the admission, yet the lifetime is already cancelled and
		// the slot is no longer current; nothing is retired.
		if s.lifetime.Err() == nil || current() || retired() || s.current.closing {
			t.Fatalf("%s: shutdown did not cancel first and leave the slot for the admission", mode)
		}
		if mode == "context ends" {
			cancel()
			if class := connectorGateClass(connectorGateResultOf(t, mode, done)); class != "failure COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
				t.Fatalf("%s: %s", mode, class)
			}
			<-s.effects
			if retired() || s.current.closing {
				t.Fatalf("%s: a cancelled shutdown retired the slot", mode)
			}
			continue
		}
		<-s.effects
		if class := connectorGateClass(connectorGateResultOf(t, mode, done)); class != "outcome ok " {
			t.Fatalf("%s: %s", mode, class)
		}
		cancel()
		if s.current != nil || endpoint.closes != 1 || j.withdrawals != 1 {
			t.Fatal("shutdown did not retire the slot once the admission was free")
		}
	}
}

// Characterization of the start window: the connector endpoint may begin
// accepting inside start, before Open assigns slot.opened. Every handler the
// endpoint receives that reads slot.opened does so only after entering the
// admission gate Open holds for its whole duration, so a request that arrives in
// the window waits for Open (or ends with its context) and never sees a
// half-built slot. This test calls those handlers from inside start with the
// slot's real execution identity, both synchronously and from goroutines. Start
// is held until every goroutine is blocked in the admission gate; no effect may
// have happened by then. Once Open returns, the same requests reach their owners.
func TestComputerConnectorStartWindowHandlersNeverSeeAHalfBuiltSlot(t *testing.T) {
	s, access, _, endpoint, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	s.root.publication.approval = access.approval.Clone()
	deps, journal, native := chatMutationDependencies()
	// The shared doubles are single-threaded; the start window queues several
	// mutations that run concurrently once Open releases the gate.
	deps.repository, deps.native = &serialMutationJournal{chatMutationJournal: journal}, &serialMutationNative{chatMutationNative: native}
	var err error
	if s.mutations, err = settingsMutationIngress(s.root, deps); err != nil {
		t.Fatal(err)
	}
	var selections atomic.Int32
	s.processes = func(context.Context, *execution.Lease, connectorShellRequest) (processsvc.Prepared, processsvc.ObservationWorkspace, error) {
		selections.Add(1)
		return nil, nil, errors.New("fixture has no shell producer")
	}
	var launched port.ConnectorLaunch
	access.onPublish = func(launch port.ConnectorLaunch) { launched = launch }
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	digest := strings.Repeat("d", 64)
	type probeCall struct {
		operation string
		body      any
	}
	probesFor := func(b wire.ComputerConnectorBinding, e wire.ComputerConnectorExecution) map[string]probeCall {
		return map[string]probeCall{
			"computer.workspace.write":         {id(10), wire.ComputerConnectorWrite{Execution: e, CallId: "call", WorkspaceId: "work", RelativePath: "note.md", Content: "x"}},
			"computer.workspace.edit":          {id(11), wire.ComputerConnectorEdit{Execution: e, CallId: "call", WorkspaceId: "work", RelativePath: "edit.md", ExpectedSHA256: digest, Edits: []wire.ComputerTextEdit{{OldText: "a", NewText: "b"}}}},
			"computer.workspace.remove":        {id(12), wire.ComputerConnectorRemove{Execution: e, CallId: "call", WorkspaceId: "work", RelativePath: "remove.md", ExpectedSHA256: digest}},
			"computer.workspace.mutation.read": {"", wire.ComputerConnectorMutationRead{Execution: e, CallId: "call", WorkspaceId: "work", RelativePath: "unwritten.md", OperationId: id(15)}},
			"computer.process.start":           {id(13), wire.ComputerConnectorProcessStart{Execution: e, CallId: "call", WorkspaceId: "work", RelativeCwd: ".", Command: "probe"}},
			"computer.process.read":            {"", wire.ComputerConnectorProcessRead{Execution: e, CallId: "call", OperationId: id(16), Handle: "handle", StdoutOffset: "0", StderrOffset: "0"}},
			"computer.process.cancel":          {id(14), wire.ComputerConnectorProcessCancel{Execution: e, CallId: "call", OperationId: id(16), Handle: "handle"}},
			"computer.connector.verification":  {"", wire.ComputerConnectorVerificationQuery{Binding: b}},
		}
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
	type named struct {
		name   string
		result connectorGateResult
	}
	var probes map[string]probeCall
	var used wire.ComputerConnectorExecution
	synchronous := map[string]connectorGateResult{}
	asynchronous := make(chan named, 8)
	s.start = func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		if len(s.effects) != 1 {
			t.Error("Open does not hold the admission gate while start runs")
		}
		real := wire.ComputerConnectorExecution{OwnerId: launched.Admission.Identity.OwnerID, SessionId: launched.Admission.Identity.SessionID, TaskId: launched.Admission.Identity.TaskID,
			TaskEpoch: "1", ParticipantId: launched.Participant.ParticipantID, TurnId: launched.TurnCorrelation, Generation: "1"}
		used, probes = real, probesFor(b, real)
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
		}
		for name, p := range probes {
			method := methods[name]
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				asynchronous <- named{name, call(ctx, method, p)}
			}()
		}
		// Barrier: hold start until every goroutine is blocked in the gate.
		if !connectorGateBlocked(len(probes)) {
			t.Error("start-window goroutines never all reached the admission gate")
		}
		if len(s.effects) != 1 {
			t.Error("gate released while start-window requests were queued")
		}
		s.mutations.mu.Lock()
		operations := len(s.mutations.operations)
		s.mutations.mu.Unlock()
		if operations != 0 || native.calls != 0 || journal.admits != 0 || journal.saves != 0 || selections.Load() != 0 || len(asynchronous) != 0 {
			t.Errorf("an effect happened while the slot was incomplete: operations=%d native=%d admits=%d saves=%d selections=%d answered=%d",
				operations, native.calls, journal.admits, journal.saves, selections.Load(), len(asynchronous))
		}
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: b, SocketPath: "/private/tmp/fixture.sock", Token: strings.Repeat("a", 64)}
		endpoint.methods = methods
		return endpoint, nil
	}
	opened, err := s.Open(context.Background(), "open", in)
	if err != nil {
		t.Fatal(err)
	}
	if len(synchronous) != len(probes) || len(probes) == 0 {
		t.Fatalf("probed %d of %d handlers", len(synchronous), len(probes))
	}
	// The probes carried the identity Open later published, so a request that
	// had passed the gate early could have taken effect.
	if used != opened.Execution {
		t.Fatalf("probes used %+v, slot opened %+v", used, opened.Execution)
	}
	const (
		storeRefused   = "outcome refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
		processUnknown = "outcome unknown PROCESS_OUTCOME_UNKNOWN"
	)
	// While Open holds the gate a call ends with its context, whatever it asks.
	inStart := map[string]string{
		"computer.workspace.write": storeRefused, "computer.workspace.edit": storeRefused, "computer.workspace.remove": storeRefused,
		"computer.workspace.mutation.read": storeRefused, "computer.connector.verification": storeRefused,
		"computer.process.start": processUnknown, "computer.process.read": processUnknown, "computer.process.cancel": processUnknown,
	}
	// Each queued request then reaches its owner against the finished slot and
	// answers differently from the in-window refusal. The three mutations take
	// effect and the verification query is answered. The fixture has no process
	// repository or producer, so process requests stop at their own refusal
	// after passing the slot check; they cannot succeed here and reach no shell.
	afterOpen := map[string]string{
		"computer.workspace.write": "outcome ok ", "computer.workspace.edit": "outcome ok ", "computer.workspace.remove": "outcome ok ",
		"computer.workspace.mutation.read": "outcome refused COMPUTER_MUTATION_OPERATION_NOT_FOUND", "computer.connector.verification": "outcome ok ",
		"computer.process.start": "outcome refused PROCESS_UNAVAILABLE", "computer.process.read": "outcome refused PROCESS_HANDLE_MISMATCH",
		"computer.process.cancel": "outcome refused PROCESS_UNAVAILABLE",
	}
	for name, got := range synchronous {
		if class := connectorGateClass(got); class != inStart[name] {
			t.Errorf("in-start %s: %s, want %s", name, class, inStart[name])
		}
	}
	for range probes {
		select {
		case got := <-asynchronous:
			if class := connectorGateClass(got.result); class != afterOpen[got.name] {
				t.Errorf("window %s: %s, want %s", got.name, class, afterOpen[got.name])
			}
		case <-time.After(10 * time.Second):
			t.Fatal("a start-window handler never finished")
		}
	}
	s.mutations.mu.Lock()
	operations := len(s.mutations.operations)
	s.mutations.mu.Unlock()
	if operations != 3 || native.calls != 3 || journal.admits != 3 || journal.saves != 3 || selections.Load() != 0 {
		t.Fatalf("after Open: operations=%d native=%d admits=%d saves=%d selections=%d", operations, native.calls, journal.admits, journal.saves, selections.Load())
	}
}

type serialMutationJournal struct {
	mu sync.Mutex
	*chatMutationJournal
}

func (j *serialMutationJournal) Admit(ctx context.Context, input *mutationstate.State) (port.MutationAdmission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.chatMutationJournal.Admit(ctx, input)
}
func (j *serialMutationJournal) Save(ctx context.Context, input *mutationstate.State) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.chatMutationJournal.Save(ctx, input)
}
func (j *serialMutationJournal) Load(ctx context.Context, key mutationstate.Identity) (*mutationstate.State, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.chatMutationJournal.Load(ctx, key)
}

type serialMutationNative struct {
	mu sync.Mutex
	*chatMutationNative
}

func (n *serialMutationNative) Mutate(ctx context.Context, input port.MutationRequest) (*port.MutationReceipt, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.chatMutationNative.Mutate(ctx, input)
}

// connectorGateCount reports how many goroutines are blocked in select inside
// the connector's admission gate (enter). It reads goroutine stacks, so it
// observes the blocking itself instead of assuming it after a delay.
func connectorGateCount() int {
	buffer := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buffer, true)
		if n < len(buffer) {
			buffer = buffer[:n]
			break
		}
		buffer = make([]byte, 2*len(buffer))
	}
	count := 0
	for _, g := range strings.Split(string(buffer), "\n\n") {
		header, _, _ := strings.Cut(g, "\n")
		if strings.Contains(header, "[select") && strings.Contains(g, "(*computerConnector).enter(") {
			count++
		}
	}
	return count
}

// connectorGateBlocked waits, bounded, until exactly n goroutines are blocked
// in the admission gate.
func connectorGateBlocked(n int) bool {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if connectorGateCount() == n {
			return true
		}
		runtime.Gosched()
	}
	return false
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

// connectorRegistry lists each method name with its Concurrent flag, sorted.
func connectorRegistry(methods map[string]desktop.Method) []string {
	var out []string
	for name, method := range methods {
		out = append(out, fmt.Sprintf("%s concurrent=%t", name, method.Concurrent))
	}
	slices.Sort(out)
	return out
}

// Registry parity: the host-pipe connector methods and the socket methods one
// Open registers (with the mutation ledger and a shell producer selected) keep
// their exact names and Concurrent flags across the connector moves.
func TestComputerConnectorRegistryParity(t *testing.T) {
	s, _, _, endpoint, in := newConnectorFixture(t)
	deps, _, _ := chatMutationDependencies()
	var err error
	if s.mutations, err = settingsMutationIngress(s.root, deps); err != nil {
		t.Fatal(err)
	}
	s.processes = func(context.Context, *execution.Lease, connectorShellRequest) (processsvc.Prepared, processsvc.ObservationWorkspace, error) {
		return nil, nil, errors.New("fixture has no shell producer")
	}
	host := []string{
		"computer.connector.close concurrent=false",
		"computer.connector.health concurrent=false",
		"computer.connector.open concurrent=false",
		"computer.connector.polling concurrent=false",
		"computer.connector.verification concurrent=false",
		"computer.process.audit concurrent=true",
		"computer.selftest.history concurrent=true",
		"computer.selftest.marker.begin concurrent=true",
		"computer.selftest.marker.history concurrent=true",
		"computer.selftest.observe concurrent=true",
		"computer.selftest.reserve concurrent=true",
		"computer.selftest.start concurrent=true",
	}
	if got := connectorRegistry(s.Methods()); !slices.Equal(got, host) {
		t.Fatalf("host registry changed:\n%s", strings.Join(got, "\n"))
	}
	if _, err := s.Open(context.Background(), "open", in); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown() })
	socket := []string{
		"computer.connector.catalogueverify concurrent=false",
		"computer.connector.verification concurrent=false",
		"computer.connector.verify concurrent=false",
		"computer.process.cancel concurrent=true",
		"computer.process.read concurrent=true",
		"computer.process.start concurrent=true",
		"computer.workspace.bootstrap concurrent=false",
		"computer.workspace.catalogue concurrent=false",
		"computer.workspace.edit concurrent=true",
		"computer.workspace.list concurrent=false",
		"computer.workspace.mutation.read concurrent=true",
		"computer.workspace.read concurrent=false",
		"computer.workspace.readdiagnosticauthorize concurrent=false",
		"computer.workspace.remove concurrent=true",
		"computer.workspace.search concurrent=false",
		"computer.workspace.write concurrent=true",
	}
	if got := connectorRegistry(endpoint.methods); !slices.Equal(got, socket) {
		t.Fatalf("socket registry changed:\n%s", strings.Join(got, "\n"))
	}
}
