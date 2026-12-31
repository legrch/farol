package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	commandcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	rootcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	workspacedomain "github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/lifecycle"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	holding "github.com/legrch/farol/tests/support/admission"
	"github.com/legrch/farol/tests/support/files"
	"github.com/legrch/farol/tests/support/mapping"
	"github.com/legrch/farol/tests/support/taskfixture"
	"github.com/legrch/farol/tests/support/temporary"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// connectorParts are the parts of one slot as composition makes them.
type connectorParts = rootcap.Parts[map[string]envelope.Method]

// computerConnector is these composition tests' view of the module connector
// beside its root.
type computerConnector struct {
	*Connector
	root *ComputerIngress
}

func composeConnector(ctx context.Context, root *ComputerIngress, journal computerrepo.ConnectorJournal, clock port.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (computerclient.ConnectorTransport, error), originalStop computerrepo.OriginalStopValidator, restriction computerrepo.StopRestriction) (*computerConnector, error) {
	connector, err := root.connector(ctx, BuildID, journal, clock, start, originalStop, holding.Restriction(restriction))
	if err != nil {
		return nil, err
	}
	return &computerConnector{Connector: connector, root: root}, nil
}

// viewConnector is that view of the connector a runtime composed.
func viewConnector(r *container) *computerConnector {
	return &computerConnector{Connector: r.computer().connector, root: r.computer().ingress}
}

// Open, Close and what follows ask the session as the start, the original Stop's
// owner and the checks do, in the wire's values these tests are written in.
func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if envelope.ValidateValue("ComputerConnectorOpen", in) != nil {
		return nil, workspacedomain.Unavailable()
	}
	command := connectordomain.OpenCommand{OperationID: operation, Publication: mapping.PublicationFromWire(in.Publication), RuntimeID: in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration, LaunchDigest: in.LaunchDigest, LifecycleRoot: in.LifecycleRoot}
	if in.RecoveryFrom != nil {
		from := mapping.BindingFromWire(*in.RecoveryFrom)
		command.RecoveryFrom = &from
	}
	out, err := s.Service.Open(ctx, command)
	if err != nil {
		return nil, err
	}
	opened := connectorinfra.OpenedToWire(out)
	return &opened, nil
}

func (s *computerConnector) Close(ctx context.Context, operation string, in wire.ComputerConnectorClose) (*wire.ComputerConnectorClosed, error) {
	if envelope.ValidateValue("ComputerConnectorClose", in) != nil {
		return nil, workspacedomain.Unavailable()
	}
	parent, id := "", s.Edits().Identity()
	if in.OriginalStopParent != nil {
		parent = *in.OriginalStopParent
	}
	closed := &wire.ComputerConnectorClosed{Binding: in.Binding, Closed: true}
	receipt := connectordomain.CloseReceipt{Binding: mapping.BindingFromWire(in.Binding)}
	acknowledge := func(recovery string) (string, error) {
		receipt.Recovery, closed.Recovery = recovery, &recovery
		return connectorinfra.Digest{}.CloseDigest(receipt)
	}
	_, err := s.Service.Close(ctx, connectordomain.CloseCommand{OperationID: operation, Binding: receipt.Binding, OriginalStopParent: parent,
		Ordinary: in.Reason == nil, OwnerStop: in.Reason != nil && *in.Reason == "owner_stop",
		OwnerID: id.OwnerID, ComputerID: id.ComputerID}, acknowledge)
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
	typed, err := invocation.Open(bind.Connector(s.Service))
	if err != nil {
		panic(err)
	}
	methods := s.Connector.Methods()
	maps.Copy(methods, typed)
	return methods
}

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

func newConnectorFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *workspacefixture.Settings, *connectorEndpointFixture, wire.ComputerConnectorOpen) {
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

// connectorSlotHandle is the usable current slot, read under the session's
// admission. Never read slot state through it. Use it only to pass a slot into
// boot wiring or to reach the boot parts it needs (owner, guard, route).
func connectorSlotHandle(t *testing.T, s *computerConnector) *session.Slot[*connectorParts] {
	t.Helper()
	release, err := holding.Hold(context.Background(), s.Service)
	if err != nil {
		t.Fatal("no usable current slot", err)
	}
	defer release()
	current := reflect.ValueOf(s.Service).Elem().FieldByName("current")
	if current.IsNil() || current.Elem().FieldByName("closing").Bool() || current.Elem().FieldByName("startupUncertain").Bool() {
		t.Fatal("no usable current slot")
	}
	return (*session.Slot[*connectorParts])(current.UnsafePointer())
}

func connectorMutationFixture(t *testing.T) (*computerConnector, *connectorJournalFixture, *chatMutationJournal, *chatMutationNative, wire.ComputerConnectorOpen) {
	t.Helper()
	s, access, _, endpoint, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	in.Publication = s.root.approve(access.approval)
	deps, journal, native := chatMutationDependencies()
	var err error
	s.root.mutations, err = SettingsMutations(s.root.held, s.root.root, s.root.operations, deps)
	if err != nil {
		t.Fatal(err)
	}
	endpoint.open(t, s, "open", in)
	return s, access, journal, native, in
}

// computerMutationDependencies is the write owners a test composes over.
type computerMutationDependencies = computercapability.MutationOwners

// unservedJournal holds what a journal double does not serve, one level below
// what it does.
type unservedJournal struct{ computerrepo.MutationJournal }

// emptyProcessJournal is a working journal that holds no process: it reserves
// and publishes none, and has none to read.
type emptyProcessJournal struct{}

func (emptyProcessJournal) ConnectorProcessReservation(processdomain.ConnectorScope) (computerrepo.ProcessReservation, error) {
	return nil, errors.New("no reservation")
}

func (emptyProcessJournal) PublishProcessTerminal(context.Context, processdomain.Completion) (string, error) {
	return "", errors.New("no publication")
}

func (emptyProcessJournal) LoadProcessTerminal(context.Context, mutation.Identity) (*processdomain.Completion, error) {
	return nil, nil
}

func (emptyProcessJournal) LoadProcessOutput(context.Context, mutation.Identity, string, []processdomain.OutputChunk) ([][]byte, error) {
	return nil, errors.New("no such output")
}

type chatMutationJournal struct {
	// What this double does not serve is refused.
	unservedJournal
	emptyProcessJournal
	records               map[mutation.Identity]mutation.State
	admits, saves, loads  int
	admitFault, saveFault string
	beforeAdmit           func()
}

func (j *chatMutationJournal) Admit(_ context.Context, input *mutation.State) (computerrepo.MutationAdmission, error) {
	j.admits++
	if j.beforeAdmit != nil {
		j.beforeAdmit()
	}
	if j.admitFault == "before" {
		return computerrepo.MutationAdmission{}, errors.New("controlled uncertain admit")
	}
	key := input.Binding().Identity
	if old, ok := j.records[key]; ok {
		copy := old.Clone()
		return computerrepo.MutationAdmission{Status: computerrepo.MutationExisting, Record: &copy}, nil
	}
	j.records[key] = input.Clone()
	if j.admitFault == "after" {
		return computerrepo.MutationAdmission{}, errors.New("controlled lost admit ACK")
	}
	copy := input.Clone()
	status := computerrepo.MutationAdmitted
	if j.admitFault == "existing" {
		status = computerrepo.MutationExisting
	}
	return computerrepo.MutationAdmission{Status: status, Record: &copy}, nil
}

func (j *chatMutationJournal) Save(_ context.Context, input *mutation.State) error {
	j.saves++
	if j.saveFault == "before" {
		return errors.New("controlled uncertain Save")
	}
	key := input.Binding().Identity
	old, ok := j.records[key]
	if !ok {
		return errors.New("missing controlled intent")
	}
	next, err := old.Apply(*input)
	if err != nil {
		return err
	}
	j.records[key] = next.Clone()
	if j.saveFault == "after" {
		return errors.New("controlled lost Save ACK")
	}
	return nil
}

func (j *chatMutationJournal) Load(_ context.Context, key mutation.Identity) (*mutation.State, error) {
	j.loads++
	old, ok := j.records[key]
	if !ok {
		return nil, nil
	}
	copy := old.Clone()
	return &copy, nil
}

type chatMutationNative struct {
	files.Unasked
	calls int
	after func()
	seen  computerstore.MutationRequest
}

func (n *chatMutationNative) Mutate(ctx context.Context, input computerstore.MutationRequest) (*computerstore.MutationReceipt, error) {
	n.calls++
	n.seen = input
	if input.BeforePublish == nil {
		return nil, errors.New("missing original lease check")
	}
	if err := input.BeforePublish(ctx); err != nil {
		return nil, err
	}
	receipt := &computerstore.MutationReceipt{Operation: string(input.Operation.Kind()), RelativePath: input.Operation.Path()}
	var text string
	switch value := input.Operation.(type) {
	case mutation.Write:
		receipt.BeforeSHA256 = value.ExpectedSHA256
		text = value.Content
	case mutation.Edit:
		hash := value.ExpectedSHA256
		receipt.BeforeSHA256 = &hash
		receipt.Replacements = uint32(len(value.Edits))
		for _, edit := range value.Edits {
			text += edit.NewText
		}
	case mutation.Remove:
		hash := value.ExpectedSHA256
		receipt.BeforeSHA256 = &hash
		if n.after != nil {
			n.after()
		}
		return receipt, nil
	default:
		return nil, errors.New("unexpected controlled operation")
	}
	receipt.Bytes = uint64(len(text))
	digest := sha256.Sum256([]byte(text))
	receipt.AfterSHA256 = hex.EncodeToString(digest[:])
	if n.after != nil {
		n.after()
	}
	return receipt, nil
}

func chatMutationDependencies() (computerMutationDependencies, *chatMutationJournal, *chatMutationNative) {
	journal := &chatMutationJournal{records: map[mutation.Identity]mutation.State{}}
	native := &chatMutationNative{}
	return computerMutationDependencies{Repository: journal, Native: native, Digester: filesystem.Digester{}}, journal, native
}

// Snapshot before releasing a controlled child so the wait cannot contend with
// the publisher's out-of-gate checks after completion or an original cancel ACK.
func processCollectionDone(s *computerConnector, operation string) <-chan struct{} {
	var done <-chan struct{}
	commandsLedger(s.mutations()).With(func(held computerrepo.LedgerHeld[*commandcap.Attempt]) {
		attempt, _ := held.Attempt(operation)
		done = attempt.CollectionDone()
	})
	return done
}

// Real normal Go composition, private Darwin socket, journal and filesystem.
// Workspace approval and the inherited-host open call are explicit fixtures.
// This test launches no app/child/provider and does not qualify Electron/MCP or
// host retirement. Only its own disposable roots are used.
type nativeMutationPeer struct {
	stream net.Conn
	opened wire.ComputerConnectorOpened
	next   int
}

func openNativeMutationPeer(t *testing.T, runtime *container, publication wire.ComputerAuthorityPublication, suffix string) *nativeMutationPeer {
	t.Helper()
	opened, err := viewConnector(runtime).Open(context.Background(), "open-"+suffix, wire.ComputerConnectorOpen{Publication: publication, RuntimeId: "runtime-" + suffix, ConnectorGeneration: suffix, LaunchDigest: strings.Repeat("b", 64)})
	if err != nil {
		t.Fatal("native connector open failed", err)
	}
	root := filepath.Dir(opened.Endpoint.SocketPath)
	rootInfo, err := os.Lstat(root)
	if err != nil {
		t.Fatal(err)
	}
	socketInfo, err := os.Lstat(opened.Endpoint.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(root) != temporary.Parent() || !strings.HasPrefix(filepath.Base(root), "farol-mcp-") {
		t.Fatal("unexpected owned socket root")
	}
	t.Cleanup(func() {
		// Close the exact selected owner before test-owned unlink. Changed or
		// failed roots remain evidence; no glob or stale cleanup is performed.
		if current, err := runtime.computer().connector.Service.CurrentStopBinding(context.Background()); err == nil && current.RuntimeID == opened.Endpoint.Binding.RuntimeId &&
			current.BackendGeneration == opened.Endpoint.Binding.BackendGeneration && current.ConnectorGeneration == opened.Endpoint.Binding.ConnectorGeneration {
			if _, err := viewConnector(runtime).Close(context.Background(), "close-"+suffix, wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding}); err != nil {
				t.Error(err)
				return
			}
		}
		if t.Failed() {
			return
		}
		a, e1 := os.Lstat(root)
		b, e2 := os.Lstat(opened.Endpoint.SocketPath)
		if e1 != nil || e2 != nil || !os.SameFile(a, rootInfo) || !os.SameFile(b, socketInfo) {
			t.Error("native socket cleanup identity changed")
			return
		}
		if err := os.Remove(opened.Endpoint.SocketPath); err != nil {
			t.Error(err)
			return
		}
		if err := os.Remove(root); err != nil {
			t.Error(err)
		}
	})
	stream, err := net.DialTimeout("unix", opened.Endpoint.SocketPath, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stream.Close() })
	if err := stream.SetDeadline(time.Now().Add(15 * time.Second)); err != nil {
		t.Fatal(err)
	}
	writeNativeMutationJSON(t, stream, wire.ComputerConnectorHello{Binding: opened.Endpoint.Binding, Token: opened.Endpoint.Token})
	raw, err := ipc.ReadFrame(stream)
	var ack wire.ComputerConnectorBinding
	if err != nil || json.Unmarshal(raw, &ack) != nil || ack != opened.Endpoint.Binding {
		t.Fatal("native socket auth failed")
	}
	hello, _ := json.Marshal(wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: opened.Endpoint.Binding.BuildId, ProfileId: opened.Endpoint.Binding.ProfileId})
	writeNativeMutationJSON(t, stream, wire.Request{Jsonrpc: "2.0", Id: taskfixture.WireTestID(1), Method: "core.handshake", Params: wire.Call{Body: hello}})
	raw, err = ipc.ReadFrame(stream)
	var response wire.Response
	var identity wire.Identity
	if err != nil || wire.Validate("Response", raw) != nil || json.Unmarshal(raw, &response) != nil || response.Result == nil || response.Result.Status != "ok" || json.Unmarshal(response.Result.Data, &identity) != nil {
		t.Fatal("native handshake failed")
	}
	for _, name := range []string{"computer.workspace.write", "computer.workspace.edit", "computer.workspace.mutation.read"} {
		if !slices.Contains(identity.Capabilities, name) {
			t.Fatal("normal Go runtime omitted mutation route", name)
		}
	}
	return &nativeMutationPeer{stream: stream, opened: *opened, next: 1}
}

func writeNativeMutationJSON(t *testing.T, stream net.Conn, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	if err := ipc.WriteFrame(stream, raw); err != nil {
		t.Fatal(err)
	}
}

func (p *nativeMutationPeer) call(t *testing.T, method, operation string, body any) *wire.Outcome {
	t.Helper()
	p.next++
	id := taskfixture.WireTestID(p.next)
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	bound := wire.Context{ProfileId: p.opened.Endpoint.Binding.ProfileId, BackendGeneration: p.opened.Endpoint.Binding.BackendGeneration}
	params := wire.Call{Context: &bound, Body: raw}
	if operation != "" {
		params.OperationId = &operation
	}
	writeNativeMutationJSON(t, p.stream, wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: params})
	raw, err = ipc.ReadFrame(p.stream)
	var reply wire.Response
	if err != nil || wire.Validate("Response", raw) != nil || json.Unmarshal(raw, &reply) != nil || reply.Result == nil || reply.Result.RequestId != id || reply.Result.Context != bound || (reply.Result.OperationId == nil) != (operation == "") || operation != "" && *reply.Result.OperationId != operation {
		t.Fatal("native reply lost correlation", err)
	}
	return reply.Result
}

// launchState is a private state directory for the launch root of one native
// runtime.
func launchState(t *testing.T) string {
	t.Helper()
	directory, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = errors.Join(os.Chmod(directory, 0o700), os.MkdirAll(lifecyclerepo.Root(directory), 0o700))
	}
	if err != nil {
		t.Fatal(err)
	}
	return directory
}

// nativeContract is the digest of the launch contract of one connection. A real
// contract names its connection, so a later launch never brings the digest of an
// earlier one, which stays revoked.
func nativeContract(connectorGeneration string) string {
	sum := sha256.Sum256([]byte(connectorGeneration))
	return hex.EncodeToString(sum[:])
}

func prepareNativeLaunch(t *testing.T, runtime *container, connectorGeneration string) {
	t.Helper()
	now, err := runtime.launch.lifetime.Revision(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := runtime.launch.lifetime.Prepare(context.Background(), nativeContract(connectorGeneration), now); err != nil {
		t.Fatal(err)
	}
}

// join makes the connection a member of the launch root, which its first call
// has to do.
func (p *nativeMutationPeer) join(t *testing.T) *nativeMutationPeer {
	t.Helper()
	if out := p.call(t, "computer.member.join", "", wire.ComputerMemberJoin{Digest: nativeContract(p.opened.Endpoint.Binding.ConnectorGeneration)}); out.Status != "ok" {
		t.Fatal("native member refused", out.Status, out.Code)
	}
	return p
}
