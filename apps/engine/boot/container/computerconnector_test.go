package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	selftestsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/socket"
	"github.com/legrch/farol/tests/support/mapping"
)

// computerConnector is these composition tests' view of the module connector
// beside its root.
type computerConnector struct {
	*connectorrpc.Connector
	root *ComputerIngress
}

func composeConnector(ctx context.Context, root *ComputerIngress, journal computerrepo.ConnectorJournal, clock port.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*computerConnector, error) {
	connector, err := root.connector(ctx, BuildID, journal, clock, start, originalStop, restriction)
	if err != nil {
		return nil, err
	}
	return &computerConnector{Connector: connector, root: root}, nil
}

// viewConnector is that view of the connector a runtime composed.
func viewConnector(r *nativeRuntime) *computerConnector {
	return &computerConnector{Connector: r.connector, root: r.ingress}
}

// Open, Close and what follows ask the session as the start, the original Stop's
// owner and the checks do, in the wire's values these tests are written in.
func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if envelope.ValidateValue("ComputerConnectorOpen", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	command := session.OpenCommand{OperationID: operation, Publication: mapping.PublicationFromWire(in.Publication), RuntimeID: in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration, LaunchDigest: in.LaunchDigest, Challenge: in.ChallengeSha256, LifecycleRoot: in.LifecycleRoot}
	if in.RecoveryFrom != nil {
		from := mapping.BindingFromWire(*in.RecoveryFrom)
		command.RecoveryFrom = &from
	}
	out, err := s.Service.Open(ctx, command)
	if err != nil {
		return nil, err
	}
	opened := connectorinfra.OpenedToWire(out.Opened)
	return &opened, nil
}

func (s *computerConnector) Close(ctx context.Context, operation string, in wire.ComputerConnectorClose) (*wire.ComputerConnectorClosed, error) {
	if envelope.ValidateValue("ComputerConnectorClose", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	parent, id := "", s.Edits().Identity()
	if in.OriginalStopParent != nil {
		parent = *in.OriginalStopParent
	}
	closed := &wire.ComputerConnectorClosed{Binding: in.Binding, Closed: true}
	receipt := connectordomain.CloseReceipt{Binding: mapping.BindingFromWire(in.Binding)}
	_, err := s.Service.Close(ctx, session.CloseCommand{OperationID: operation, Binding: receipt.Binding, OriginalStopParent: parent,
		Ordinary: in.Reason == nil, OwnerStop: in.Reason != nil && *in.Reason == "owner_stop",
		OwnerID: id.OwnerID, ComputerID: id.ComputerID, Ledger: s.Edits().Ledger(),
		Acknowledge: func(recovery string) (string, error) {
			receipt.Recovery, closed.Recovery = recovery, &recovery
			return connectorinfra.Digest{}.CloseDigest(receipt)
		}})
	if err != nil {
		return nil, err
	}
	return closed, nil
}

// Methods are the host-pipe methods the runtime registers for this connector.
func (s *computerConnector) Methods() map[string]envelope.Method {
	if s == nil {
		return nil
	}
	typed, err := invocation.Open(bind.Connector(s.Service), bind.SelfTest(true, SelfTestSelection(func() func(context.Context) (*selftestsvc.Slot, error) {
		return s.root.selfTest(s.Connector)
	})))
	if err != nil {
		panic(err)
	}
	methods := s.Connector.Methods()
	maps.Copy(methods, typed)
	return methods
}

// Which shared methods a connector's socket may serve, name for name: the
// modules' lists add up to exactly this and require exactly this. A connection's
// own computer.member.join, leave and observe stand on no list.
func TestTheSocketServesExactlyThesePublishedMethods(t *testing.T) {
	process := []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}
	want := socket.Published{
		"computer.workspace.search":          nil,
		"computer.workspace.read":            nil,
		"computer.workspace.list":            nil,
		"computer.workspace.catalogue":       nil,
		"computer.workspace.bootstrap":       nil,
		"computer.workspace.write":           nil,
		"computer.workspace.edit":            nil,
		"computer.workspace.remove":          nil,
		"computer.workspace.mutation.read":   nil,
		"computer.connector.verify":          nil,
		"computer.connector.catalogueverify": nil,
		"computer.connector.verification":    nil,
		"computer.process.start":             process,
		"computer.process.read":              process,
		"computer.process.cancel":            process,
		"operation.log.append":               nil,
		"operation.log.labels":               nil,
		"operation.log.lookup":               nil,
		"operation.log.flush":                nil,
		"task.codex.selected.read":           nil,
		"task.handoff.catalogue":             nil,
		"task.handoff.list":                  nil,
		"task.handoff.status":                nil,
		"task.handoff.result":                nil,
		"task.handoff.operation":             nil,
		"task.handoff.create":                reads,
		"task.handoff.message":               reads,
		"task.handoff.continue":              reads,
		"task.handoff.stop":                  reads,
	}
	got, err := publishedMethods()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("published methods = %v, %v", got, err)
	}
	// The socket serves what a slot has of the connector's session, and no more.
	slot, err := bind.SlotConnector[*connectorrpc.Parts](nil, nil)
	if err != nil || len(slot) != 3 {
		t.Fatal(slot, err)
	}
	for name := range slot {
		if _, ok := got[name]; !ok {
			t.Error("a slot's method is not published", name)
		}
	}
	for name := range got {
		if !wire.KnownMethod(name) {
			t.Error("not a method of the wire", name)
		}
	}
}

// HoldPublication serializes publication IO with this root's host admission
// paths.
func (s *computerConnector) HoldPublication(fn func() error) error {
	return publication.Session[*connectorrpc.Parts]{Publications: s.root.root}.HoldPublication(fn)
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

func (j *connectorJournalFixture) ResumeConnector(ctx context.Context, in computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	var out computerrepo.ConnectorPublication
	err := j.WithSnapshot(ctx, in.Participant.ParticipantID, func(v port.AccessSnapshot) error {
		if v.Participant == nil || v.Approval == nil {
			return errors.New("fixture participant not live")
		}
		out = computerrepo.ConnectorPublication{Revision: j.revision, Participant: v.Participant.Clone(), Approval: v.Approval.Clone()}
		return nil
	})
	return out, err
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

type connectorEndpointFixture struct {
	value      wire.ComputerConnectorEndpoint
	methods    map[string]envelope.Method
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
	return mapping.OpenedFromWire(*e.current(t))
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
	return mapping.EndpointFromWire(e.value)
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
	s, err := composeConnector(ctx, root, j, store.clock, func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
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

// connectorSlotHandle is the usable current slot, read through the admission
// as a self-test request reads it. The boot self-test wiring still takes
// *connectorrpc.Slot; never read slot state through it. Use it only to pass a
// slot into that wiring or to reach the boot parts it needs (owner, guard,
// route).
func connectorSlotHandle(t *testing.T, s *computerConnector) *connectorrpc.Slot {
	t.Helper()
	out, err := s.Service.SelfTestSlot(context.Background(), session.SelfTestSlotQuery{})
	if err != nil {
		t.Fatal("no usable current slot", err)
	}
	return out.Slot.(*connectorrpc.Slot)
}

func TestComputerConnectorRuntimeWithdrawsIngressBeforeDrain(t *testing.T) {
	s, _, _, endpoint, in := newConnectorFixture(t)
	out := connectorOpen(t, s, "open", in)
	s.root.held.Fence.Lock()
	s.root.rootState().SetActive(true)
	previous := s.root.rootState().Revision()
	s.root.held.Fence.Unlock()
	endpoint.closing = make(chan struct{})
	endpoint.release = make(chan struct{})
	runtime := &nativeRuntime{owners: owners{ingress: s.root, connector: s.Connector}}
	done := make(chan error, 1)
	go func() { done <- runtime.Close() }()
	<-endpoint.closing
	s.root.held.Fence.Lock()
	negative := !s.root.rootState().Active() && s.root.rootState().Revision() > previous
	s.root.held.Fence.Unlock()
	if !negative {
		close(endpoint.release)
		<-done
		t.Fatal("ingress retained positive fence during drain")
	}
	e := out.Execution
	body, _ := json.Marshal(wire.ComputerListRequest{OwnerId: e.OwnerId, SessionId: e.SessionId, TaskId: e.TaskId, TaskEpoch: e.TaskEpoch, ParticipantId: e.ParticipantId, TurnId: e.TurnId, Generation: e.Generation, CallId: "during-close", WorkspaceId: "work", RelativePath: "."})
	value, requestErr := endpoint.methods["computer.workspace.list"].Handle(context.Background(), envelope.Request{RequestID: "during-close", Body: body})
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
