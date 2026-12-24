package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/port"
	computerclient "github.com/legrch/farol/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	app "github.com/legrch/farol/modules/computer/app/services/lifecycle"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	"github.com/legrch/farol/modules/computer/app/services/session"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordesktop "github.com/legrch/farol/modules/computer/desktop/connector"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
)

// computerConnector is these composition tests' view of the module connector
// beside its root.
type computerConnector struct {
	*connectordesktop.Connector
	root *ComputerIngress
}

func composeConnector(ctx context.Context, root *ComputerIngress, journal computerrepo.ConnectorJournal, clock port.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]desktop.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*computerConnector, error) {
	connector, err := newComputerConnector(ctx, root, BuildID, journal, clock, start, originalStop, restriction)
	if err != nil {
		return nil, err
	}
	return &computerConnector{Connector: connector, root: root}, nil
}

// viewConnector is that view of the connector a runtime composed.
func viewConnector(r *nativeRuntime) *computerConnector {
	return &computerConnector{Connector: r.connector, root: r.ingress}
}

// Methods are the host-pipe methods the runtime registers for this connector.
func (s *computerConnector) Methods() map[string]desktop.Method {
	if s == nil {
		return nil
	}
	return s.root.selfTest(s.Connector).Beside(s.Connector.Methods())
}

// HoldPublication serializes publication IO with this root's host admission
// paths.
func (s *computerConnector) HoldPublication(fn func() error) error {
	return connectordesktop.Gate{Publications: s.root.root}.HoldPublication(fn)
}

// mutations is the root's mutation owner as the connector reads it now.
func (s *computerConnector) mutations() *SettingsMutationIngress {
	return viewMutations(s.root.mutations)
}

// connectorEndpoint is the listener a connector serves, as these tests hold it.
type connectorEndpoint = computerclient.ConnectorTransport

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
	onPublish func(computerrepo.ConnectorLaunch)
}

func (j *connectorJournalFixture) PublishConnector(ctx context.Context, in computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	j.publications++
	if j.onPublish != nil {
		j.onPublish(in)
	}
	if j.preAdmitErr != nil {
		return computerrepo.ConnectorPublication{}, j.preAdmitErr
	}
	p, err := j.Admit(ctx, j.revision, in.Admission, in.Participant)
	if err != nil {
		return computerrepo.ConnectorPublication{}, err
	}
	if j.readbackErr != nil {
		return computerrepo.ConnectorPublication{}, j.readbackErr
	}
	if j.lost {
		return computerrepo.ConnectorPublication{}, errors.New("lost publication response")
	}
	return computerrepo.ConnectorPublication{Revision: j.revision, OriginalPublished: true, Participant: p.Clone(), Approval: j.approval.Clone()}, nil
}

func (j *connectorJournalFixture) WithdrawConnector(_ context.Context, id string) error {
	j.withdrawals++
	j.RevokeParticipant(id)
	return nil
}

// WithdrawConnectorForStop is the original Stop's withdrawal; it withdraws
// as WithdrawConnector does.
func (j *connectorJournalFixture) WithdrawConnectorForStop(ctx context.Context, _, id string) error {
	return j.WithdrawConnector(ctx, id)
}

// connectorStopParent is the one original Stop parent the fixtures' validator
// admits; an original-stop Close names it.
const connectorStopParent = "parent"

type connectorOriginalStopFixture struct{}

func (connectorOriginalStopFixture) ValidateOriginalStopConnector(_ context.Context, parent, _, _, _, _ string) error {
	if parent != connectorStopParent {
		return errors.New("foreign original stop parent")
	}
	return nil
}

// connectorOriginalStopClose closes the endpoint's current slot under the
// original Stop parent and returns the digest of the exact reply bytes, which
// the original close verification compares.
func connectorOriginalStopClose(t *testing.T, s *computerConnector, operation string) string {
	t.Helper()
	parent := connectorStopParent
	e := connectorEndpointOf(t, s)
	closed, err := s.Close(context.Background(), operation, wire.ComputerConnectorClose{Binding: e.current(t).Endpoint.Binding, OriginalStopParent: &parent})
	if err != nil || closed == nil || !closed.Closed {
		t.Fatal("original stop Close", closed, err)
	}
	e.live = false
	raw, err := json.Marshal(closed)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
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
	// afterPublish runs once the launch is published, as a client could then
	// reach the endpoint.
	afterPublish func(published []byte)
	// afterClose runs once, after the next Close of the transport returns
	// its result.
	afterClose func()
	// kept is the wire Open result of the slot this endpoint started last,
	// as the fixture that opened it received it.
	kept *wire.ComputerConnectorOpened
	// closeRequests numbers connectorClose's operations.
	closeRequests int
	// live is set by the fixtures' Opens and cleared by connectorClose.
	live bool
	// request is the Open request of the kept result.
	request wire.ComputerConnectorOpen
	// starts counts the endpoint's starts; keptStart is the start the kept
	// result came from. A start no fixture kept makes the kept result and
	// guard stale, and reading them fails the test.
	starts    atomic.Int64
	keptStart int64
	// guard is the host guard of the slot the fixtures' last successful Open
	// started, with that start; the lock witnesses of the doubles read it
	// from their own goroutines, where the admission may be held.
	guard atomic.Pointer[connectorKeptGuardOf]
	// t reports a stale kept guard from those goroutines.
	t *testing.T
}

type connectorKeptGuardOf struct {
	guard *publication.Guard
	start int64
}

// connectorKeptGuard is the host guard of s's last slot opened through the
// fixtures, or nil when there is none. A guard kept from an earlier start
// than the endpoint's latest fails the test and reads nil.
func connectorKeptGuard(s *computerConnector) *publication.Guard {
	v, ok := connectorEndpoints.Load(s)
	if !ok {
		return nil
	}
	e := v.(*connectorEndpointFixture)
	kept := e.guard.Load()
	if kept == nil {
		return nil
	}
	if kept.start != e.starts.Load() {
		e.t.Error("the kept host guard is from an earlier start than the endpoint's latest")
		return nil
	}
	return kept.guard
}

// connectorGuardFree reports whether s's kept host guard, if any, is not held.
func connectorGuardFree(s *computerConnector) bool {
	guard := connectorKeptGuard(s)
	if guard == nil {
		return true
	}
	gate := connectorGuardGate(s, guard)
	if !gate.TryLock() {
		return false
	}
	gate.Unlock()
	return true
}

// connectorGuardGate is the slot's own gate of guard.
func connectorGuardGate(s *computerConnector, guard *publication.Guard) *sync.Mutex {
	return s.root.rootState().GuardGate(guard).(*sync.Mutex)
}

// connectorEndpoints maps each fixture connector to its endpoint double, so
// helpers given only the connector reach the socket methods its start
// received and the kept wire Open result.
var connectorEndpoints sync.Map

func connectorEndpointOf(t *testing.T, s *computerConnector) *connectorEndpointFixture {
	t.Helper()
	e, ok := connectorEndpoints.Load(s)
	if !ok {
		t.Fatal("connector without a fixture endpoint")
	}
	return e.(*connectorEndpointFixture)
}

// open opens through s and keeps the wire result the caller received, the
// independent record later wire requests and comparisons use.
func (e *connectorEndpointFixture) open(t *testing.T, s *computerConnector, operation string, in wire.ComputerConnectorOpen) *wire.ComputerConnectorOpened {
	t.Helper()
	out, err := s.Open(context.Background(), operation, in)
	if err != nil {
		t.Fatal(err)
	}
	return e.keep(t, s, in, out)
}

// keep records the result of a successful Open of in through s, which a test
// ran itself (from another goroutine, say), as open records its own.
func (e *connectorEndpointFixture) keep(t *testing.T, s *computerConnector, in wire.ComputerConnectorOpen, out *wire.ComputerConnectorOpened) *wire.ComputerConnectorOpened {
	t.Helper()
	if out == nil {
		t.Fatal("no Open result to keep")
	}
	e.kept, e.live, e.request, e.keptStart = out, true, in, e.starts.Load()
	e.guard.Store(&connectorKeptGuardOf{guard: connectorSlotHandle(t, s).Attachment().Guard, start: e.keptStart})
	return out
}

// openUncertain opens through s while the launch publication's
// acknowledgement is lost: Open fails with the publication unknown and leaves
// its slot installed and startup-uncertain. The wire Open result kept is the
// one the published launch carried.
func (e *connectorEndpointFixture) openUncertain(t *testing.T, s *computerConnector, operation string, in wire.ComputerConnectorOpen) *wire.ComputerConnectorOpened {
	t.Helper()
	challenge, root := strings.Repeat("c", 64), "/private/tmp/lifecycle"
	if in.ChallengeSha256 == nil {
		in.ChallengeSha256 = &challenge
	}
	in.LifecycleRoot = &root
	e.publishErr = errors.New("publication acknowledgement lost")
	defer func() { e.publishErr = nil }()
	if out, err := s.Open(context.Background(), operation, in); out != nil || !hasCode(err, "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN") {
		t.Fatal("the lost launch acknowledgement did not leave the startup unknown", out, err)
	}
	var launch struct {
		Opened wire.ComputerConnectorOpened `json:"opened"`
	}
	if err := json.Unmarshal(e.published, &launch); err != nil || launch.Opened.Endpoint.Binding != e.value.Binding {
		t.Fatal("no published launch for the uncertain slot", err)
	}
	e.kept, e.live, e.request, e.keptStart = &launch.Opened, true, in, e.starts.Load()
	e.guard.Store(nil) // the uncertain slot is not handed out
	return e.kept
}

// connectorUncertain closes the endpoint's current slot and opens the next
// one startup-uncertain, from the kept Open request with another runtime. It
// returns the uncertain slot's kept wire Open result.
func connectorUncertain(t *testing.T, s *computerConnector) *wire.ComputerConnectorOpened {
	t.Helper()
	e := connectorEndpointOf(t, s)
	in := e.request
	connectorClose(t, s)
	in.RuntimeId = "runtime-uncertain"
	return e.openUncertain(t, s, "reopen-uncertain", in)
}

// closeFails closes the endpoint's current slot through s while the
// transport fails to close: the Close is refused and leaves the slot current
// and closing, as an unsettled endpoint does. Its owner is still withdrawn.
func (e *connectorEndpointFixture) closeFails(t *testing.T, s *computerConnector) {
	t.Helper()
	e.fail = true
	if out, err := s.Close(context.Background(), "close-unsettled", wire.ComputerConnectorClose{Binding: e.current(t).Endpoint.Binding}); err == nil || out != nil {
		t.Fatal("an unsettled endpoint closed", out, err)
	}
}

// connectorClose closes the endpoint's current slot through the host Close,
// as an ordinary close request names it.
func connectorClose(t *testing.T, s *computerConnector) *wire.ComputerConnectorClosed {
	t.Helper()
	e := connectorEndpointOf(t, s)
	e.closeRequests++
	out, err := s.Close(context.Background(), fmt.Sprintf("close-%d", e.closeRequests), wire.ComputerConnectorClose{Binding: e.current(t).Endpoint.Binding})
	if err != nil || out == nil || !out.Closed {
		t.Fatal("the current slot did not close", out, err)
	}
	e.live = false
	return out
}

// connectorOpen opens through s and keeps the wire result on its endpoint
// double.
func connectorOpen(t *testing.T, s *computerConnector, operation string, in wire.ComputerConnectorOpen) *wire.ComputerConnectorOpened {
	t.Helper()
	return connectorEndpointOf(t, s).open(t, s, operation, in)
}

// current is the kept wire Open result of the endpoint's latest start. A
// start no fixture kept fails the test instead of returning a stale result.
func (e *connectorEndpointFixture) current(t *testing.T) *wire.ComputerConnectorOpened {
	t.Helper()
	if e.kept == nil || e.keptStart != e.starts.Load() || e.kept.Endpoint.Binding != e.value.Binding {
		t.Fatal("no kept wire Open result for the endpoint's latest start")
	}
	return e.kept
}

// opened is the kept wire Open result in its domain form.
func (e *connectorEndpointFixture) opened(t *testing.T) connectordomain.Opened {
	t.Helper()
	return connectordesktop.OpenedFromWire(*e.current(t))
}

func (e *connectorEndpointFixture) PublishLaunch(_ context.Context, data []byte) (string, string, error) {
	e.published = append([]byte(nil), data...)
	digest := sha256.Sum256(data)
	if e.afterPublish != nil && e.publishErr == nil {
		e.afterPublish(e.published)
	}
	return filepath.Join(filepath.Dir(e.value.SocketPath), "computer-go-launch.json"), hex.EncodeToString(digest[:]), e.publishErr
}

// connectorUnadmittedReaders calls handler from its own goroutine, at least
// once and until stop, starting when the launch is published: the reads a
// connected client makes while Open finishes, without the admission.
type connectorUnadmittedReaders struct {
	stop  chan struct{}
	done  chan struct{}
	calls atomic.Int32
}

func startConnectorUnadmittedReaders(published []byte, handler func(published []byte)) *connectorUnadmittedReaders {
	r := &connectorUnadmittedReaders{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(r.done)
		for {
			handler(published)
			r.calls.Add(1)
			select {
			case <-r.stop:
				return
			default:
			}
		}
	}()
	return r
}

// join stops the readers and reports how many calls ran.
func (r *connectorUnadmittedReaders) join(t *testing.T) int32 {
	t.Helper()
	if r == nil {
		t.Fatal("the launch was never published")
	}
	close(r.stop)
	select {
	case <-r.done:
	case <-time.After(10 * time.Second):
		t.Fatal("unadmitted readers did not stop")
	}
	return r.calls.Load()
}

func (e *connectorEndpointFixture) Endpoint() connectordomain.Endpoint {
	return connectordesktop.EndpointFromWire(e.value)
}

func (e *connectorEndpointFixture) Retire() {}

func (e *connectorEndpointFixture) Close(context.Context) error {
	e.closes++
	if e.closing != nil {
		close(e.closing)
		<-e.release
	}
	var err error
	if e.fail {
		err = errors.New("unsettled endpoint")
	}
	if after := e.afterClose; after != nil {
		e.afterClose = nil
		after()
	}
	return err
}

func newConnectorFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *settingsNativeFixture, *connectorEndpointFixture, wire.ComputerConnectorOpen) {
	t.Helper()
	root, store, native, request := settingsFixture(t)
	store.PutApproval(store.approval)
	j := &connectorJournalFixture{settingsStoreFixture: store}
	e := &connectorEndpointFixture{t: t}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := composeConnector(ctx, root, j, store.clock, func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		e.starts.Add(1)
		e.value = wire.ComputerConnectorEndpoint{Binding: b, SocketPath: "/private/tmp/fixture.sock", Token: strings.Repeat("a", 64)}
		e.methods = methods
		return e, nil
	}, connectorOriginalStopFixture{}, store)
	if err != nil {
		t.Fatal(err)
	}
	connectorEndpoints.Store(s, e)
	t.Cleanup(func() { connectorEndpoints.Delete(s) })
	return s, j, native, e, wire.ComputerConnectorOpen{Publication: request.Publication, RuntimeId: "runtime", ConnectorGeneration: "9007199254740993", LaunchDigest: strings.Repeat("b", 64)}
}

// connectorSlotUsable reports whether s has a usable current slot, read
// through the admission by the original Stop's binding read. No slot, a
// closing slot and a startup-uncertain one all read false; the session test
// TestCurrentStopBindingRefusesEveryIncompleteSlot tells them apart.
func connectorSlotUsable(s *computerConnector) bool {
	_, err := s.CurrentStopBinding(context.Background())
	return err == nil
}

// connectorSlotHandle is the usable current slot, read through the admission
// as a self-test request reads it. The boot self-test wiring still takes
// *connectordesktop.Slot; never read slot state through it. Use it only to pass a
// slot into that wiring or to reach the boot parts it needs (owner, guard,
// route).
func connectorSlotHandle(t *testing.T, s *computerConnector) *connectordesktop.Slot {
	t.Helper()
	out, err := s.Service.SelfTestSlot(context.Background(), session.SelfTestSlotQuery{})
	if err != nil {
		t.Fatal("no usable current slot", err)
	}
	return out.Slot.(*connectordesktop.Slot)
}

func (s *computerConnector) sessionFixture() session.Fixture[*connectordesktop.Parts] {
	return session.FixtureOf(s.Service)
}

func TestComputerConnectorRuntimeWithdrawsIngressBeforeDrain(t *testing.T) {
	s, _, _, endpoint, in := newConnectorFixture(t)
	out := connectorOpen(t, s, "open", in)
	s.root.guard.mu.Lock()
	s.root.rootState().SetActive(true)
	previous := s.root.rootState().Revision()
	s.root.guard.mu.Unlock()
	endpoint.closing = make(chan struct{})
	endpoint.release = make(chan struct{})
	runtime := &nativeRuntime{owners: owners{ingress: s.root, connector: s.Connector}}
	done := make(chan error, 1)
	go func() { done <- runtime.Close() }()
	<-endpoint.closing
	s.root.guard.mu.Lock()
	negative := !s.root.rootState().Active() && s.root.rootState().Revision() > previous
	s.root.guard.mu.Unlock()
	if !negative {
		close(endpoint.release)
		<-done
		t.Fatal("ingress retained positive fence during drain")
	}
	e := out.Execution
	body, _ := json.Marshal(wire.ComputerListRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "during-close", WorkspaceId: "work", RelativePath: "."})
	value, requestErr := endpoint.methods["computer.workspace.list"].Handle(context.Background(), desktop.Request{RequestID: "during-close", Body: body})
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

// Characterization of the connector's single admission (effects) gate. It pins
// what every operation that reads the current slot does while another operation
// holds the gate, so a later move of that gate must preserve it.
type connectorGateResult struct {
	out *desktop.Outcome
	err error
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
	release, err := s.sessionFixture().Hold(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := connectorGateQueue(t, name, func() <-chan connectorGateResult { return run(ctx) })
	cancel()
	got := connectorGateResultOf(t, name, done)
	release()
	if class := connectorGateClass(got); class != wantCancelled {
		t.Fatalf("%s cancelled while waiting: %s, want %s", name, class, wantCancelled)
	}
	if after := state(); after != before {
		t.Fatalf("%s changed state while refused:\n%s\n%s", name, before, after)
	}
	if release, err = s.sessionFixture().Hold(context.Background()); err != nil {
		t.Fatal(err)
	}
	done = connectorGateQueue(t, name, func() <-chan connectorGateResult { return run(context.Background()) })
	release()
	if class := connectorGateClass(connectorGateResultOf(t, name, done)); class != wantOK {
		t.Fatalf("%s after release: %s, want %s", name, class, wantOK)
	}
}

// connectorGateCount reports how many goroutines are blocked in select inside
// the connector's one admission (the Semaphore's Enter). It reads goroutine
// stacks, so it observes the blocking itself instead of assuming it after a
// delay.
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
		if strings.Contains(header, "[select") && strings.Contains(g, "admission.(*Semaphore).Enter(") {
			count++
		}
	}
	return count
}

// connectorAdmissionHeld reports 1 while another holder has the connector
// admission and 0 when it is free, the way the tests read the length of the
// former effects channel. A probe that finds it free takes and releases it.
func connectorAdmissionHeld(s *computerConnector) int {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	release, err := s.sessionFixture().Hold(ctx)
	if err != nil {
		return 1
	}
	release()
	return 0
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

// The endpoint boot composes admits members of the launch root only: a call of
// a connection is refused until it joined with a prepared digest.
func TestTheProductEndpointServesMembersOfTheLaunchRootOnly(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the real connector listener exists only on darwin")
	}
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(directory, 0o700)
	}
	if err != nil {
		t.Fatal(err)
	}
	owned, err := newLaunchOwners(directory)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	binding := wire.ComputerConnectorBinding{BuildId: "build", ProfileId: "profile", BackendGeneration: "backend", RuntimeId: "connector-member", ConnectorGeneration: "1"}
	shared := map[string]desktop.Method{"computer.workspace.list": {Handle: func(context.Context, desktop.Request) (*desktop.Outcome, error) {
		return &desktop.Outcome{Status: "ok", Data: json.RawMessage(`{}`)}, nil
	}}}
	listener, err := dialConnector(owned.members())(ctx, binding, shared)
	if err != nil {
		cancel()
		t.Fatal("connector start failed; any partial endpoint is preserved", err)
	}
	endpoint := listener.Endpoint()
	t.Cleanup(func() {
		cancel()
		closing, stop := context.WithTimeout(context.Background(), 3*time.Second)
		defer stop()
		if err := listener.Close(closing); err != nil {
			t.Error("listener settlement unknown; preserve the connector root", err)
			return
		}
		root := filepath.Dir(endpoint.SocketPath)
		for _, name := range []string{endpoint.SocketPath, root} {
			if err := os.Remove(name); err != nil {
				t.Error("owned path not removable; preserve it", err)
				return
			}
		}
	})
	connection, err := net.Dial("unix", endpoint.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	if err := connection.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	send := func(value any) []byte {
		t.Helper()
		raw, err := json.Marshal(value)
		if err == nil {
			err = ipc.WriteFrame(connection, raw)
		}
		if err != nil {
			t.Fatal(err)
		}
		reply, err := ipc.ReadFrame(connection)
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	send(wire.ComputerConnectorHello{Binding: binding, Token: endpoint.Token})
	sequence := 0
	call := func(method, operation string, body any) string {
		t.Helper()
		params := map[string]any{"body": body}
		if method != "core.handshake" {
			params["context"] = wire.Context{ProfileId: "profile", BackendGeneration: "backend"}
		}
		if operation != "" {
			params["operationId"] = operation
		}
		sequence++
		var response wire.Response
		raw := send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params,
			"id": "desktop-call:00000000-0000-4000-8000-000000000000:" + string(rune('0'+sequence))})
		if err := json.Unmarshal(raw, &response); err != nil || response.Result == nil {
			t.Fatal(string(raw), err)
		}
		if response.Result.Code != nil {
			return response.Result.Status + " " + *response.Result.Code
		}
		return response.Result.Status
	}
	expect := func(got, want string) {
		t.Helper()
		if got != want {
			t.Fatalf("%q, want %q", got, want)
		}
	}
	expect(call("core.handshake", "", wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: "build", ProfileId: "profile"}), "ok")
	expect(call("computer.workspace.list", "", struct{}{}), "refused COMPUTER_MCP_MEMBER_UNJOINED")
	digest := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	now, err := owned.lifetime.Proof(ctx, app.ProofQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owned.lifetime.Prepare(ctx, app.PrepareCommand{Digest: digest, Seen: now.Revision}); err != nil {
		t.Fatal(err)
	}
	expect(call("computer.member.join", "", wire.ComputerMemberJoin{Digest: digest}), "ok")
	expect(call("computer.workspace.list", "", struct{}{}), "ok")
}
