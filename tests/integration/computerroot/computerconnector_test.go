package computerroot_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	publicationcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/publication"
	rootcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/root"
	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	computercapabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	digestclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/digest"
	taskcapabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	handoffrpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/handoff"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/socket"
	holding "github.com/legrch/farol/tests/support/admission"
	"github.com/legrch/farol/tests/support/computerfixture"
	"github.com/legrch/farol/tests/support/mapping"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// connectorParts are the parts of one slot as composition makes them.
type connectorParts = rootcap.Parts[map[string]envelope.Method]

// computerConnector is these composition tests' view of the module connector
// beside its root.
type computerConnector struct {
	*container.Connector
	endBackend context.CancelFunc
	root       *ComputerIngress
}

func composeConnector(ctx context.Context, composed *ComputerIngress, journal computercapabilityport.ConnectorJournal, now clock.Clock, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (clientport.ConnectorTransport, error), originalStop repoport.OriginalStopValidator, restriction repoport.StopRestriction) (*computerConnector, error) {
	return composeTimedConnector(ctx, composed, journal, now, systemclock.System{}, start, originalStop, restriction)
}

// composeTimedConnector is composeConnector over the timers of the session's
// renewal that the test chooses.
func composeTimedConnector(ctx context.Context, composed *ComputerIngress, journal computercapabilityport.ConnectorJournal, now clock.Clock, timers clientport.Timers, start func(context.Context, wire.ComputerConnectorBinding, map[string]envelope.Method) (clientport.ConnectorTransport, error), originalStop repoport.OriginalStopValidator, restriction repoport.StopRestriction) (*computerConnector, error) {
	shared := container.NewConnectorShared(ctx, composed.shared(), composed.root, composed.typed, computerfixture.Writer(composed.lateEdits), computerfixture.Commands(composed.lateCommands), composed.lateShell,
		func(taskcapabilityport.HandoffSlot) *handoffsvc.Service { return nil }, BuildID, now, timers)
	opened, err := container.NewConnectorSlot(shared, container.SlotDeps(identity.ChatGPT, journal, nil, sessioncap.NoConfirmations{}, originalStop, holding.Restriction(restriction), start))
	if err != nil {
		return nil, err
	}
	return &computerConnector{
		Connector: opened,
		root:      composed,
	}, nil
}

// hold holds the connector's one admission until the release.
func (s *computerConnector) hold(ctx context.Context) (func(), error) {
	return holding.Hold(ctx, s.Service)
}

// Open, Close and what follows ask the session as the start, the original Stop's
// owner and the checks do, in the wire's values these tests are written in.
func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if envelope.ValidateValue("ComputerConnectorOpen", in) != nil {
		return nil, workspace.Unavailable()
	}
	command := connector.OpenCommand{
		OperationID:         operation,
		Publication:         mapping.PublicationFromWire(in.Publication),
		RuntimeID:           in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration,
		LaunchDigest:        in.LaunchDigest,
		LifecycleRoot:       in.LifecycleRoot,
	}
	if in.RecoveryFrom != nil {
		from := mapping.BindingFromWire(*in.RecoveryFrom)
		command.RecoveryFrom = &from
	}
	out, err := s.Service.Open(ctx, command)
	if err != nil {
		return nil, err
	}
	opened := connectorclient.OpenedToWire(out)
	return &opened, nil
}

func (s *computerConnector) Close(ctx context.Context, operation string, in wire.ComputerConnectorClose) (*wire.ComputerConnectorClosed, error) {
	if envelope.ValidateValue("ComputerConnectorClose", in) != nil {
		return nil, workspace.Unavailable()
	}
	parent, id := "", s.Edits().Identity()
	if in.OriginalStopParent != nil {
		parent = *in.OriginalStopParent
	}
	closed := &wire.ComputerConnectorClosed{
		Binding: in.Binding,
		Closed:  true,
	}
	receipt := connector.CloseReceipt{Binding: mapping.BindingFromWire(in.Binding)}
	acknowledge := func(recovery string) (string, error) {
		receipt.Recovery, closed.Recovery = recovery, &recovery
		return digestclient.Client{}.CloseDigest(receipt)
	}
	_, err := s.Service.Close(ctx, computercapabilityport.StartSessionsCloseParams{
		Command: connector.CloseCommand{
			OperationID:        operation,
			Binding:            receipt.Binding,
			OriginalStopParent: parent,
			Ordinary:           in.Reason == nil,
			OwnerStop:          in.Reason != nil && *in.Reason == "owner_stop",
			OwnerID:            id.OwnerID,
			ComputerID:         id.ComputerID,
		},
		Acknowledge: acknowledge,
	})
	if err != nil {
		return nil, err
	}
	return closed, nil
}

func (s *computerConnector) VerifyOriginalClose(ctx context.Context, p computercapabilityport.OriginalClose) error {
	return s.Service.VerifyOriginalClose(ctx, p)
}

func (s *computerConnector) CurrentStopBinding(ctx context.Context) (computercapabilityport.StopConnectorBinding, error) {
	return s.Service.CurrentStopBinding(ctx)
}

// Methods are the host-pipe methods the runtime registers for this connector.
func (s *computerConnector) Methods() map[string]envelope.Method {
	if s == nil {
		return nil
	}
	typed, err := invocation.Open(container.ConnectorCalls(s.Service))
	if err != nil {
		panic(err)
	}
	methods := s.Connector.Methods()
	maps.Copy(methods, typed)
	return methods
}

// publishedMethods is what a connector's socket may serve, name for name, each
// with the names it requires beside it.
func publishedMethods() socket.Published {
	process := []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	full := []string{"computer.process.start", "computer.process.read", "computer.process.cancel", "computer.process.list", "computer.process.input"}
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.status", "task.handoff.result", "task.handoff.operation"}
	return socket.Published{
		"computer.workspace.search":        nil,
		"computer.workspace.read":          nil,
		"computer.workspace.list":          nil,
		"computer.workspace.catalogue":     nil,
		"computer.workspace.bootstrap":     nil,
		"computer.workspace.write":         nil,
		"computer.workspace.edit":          nil,
		"computer.workspace.remove":        nil,
		"computer.workspace.mutation.read": nil,
		"computer.connector.verification":  nil,
		"computer.process.start":           process,
		"computer.process.read":            process,
		"computer.process.list":            full,
		"computer.process.input":           full,
		"computer.process.cancel":          process,
		"operation.log.append":             nil,
		"operation.log.labels":             nil,
		"operation.log.lookup":             nil,
		"operation.log.flush":              nil,
		"task.handoff.catalogue":           nil,
		"task.handoff.list":                nil,
		"task.handoff.status":              nil,
		"task.handoff.result":              nil,
		"task.handoff.operation":           nil,
		"task.handoff.create":              reads,
		"task.handoff.message":             reads,
		"task.handoff.continue":            reads,
		"task.handoff.stop":                reads,
	}
}

// Which shared methods a connector's socket may serve: the modules' lists add up
// to exactly these and require exactly these. A connection's own
// computer.member.join, leave and observe stand on no list.
func TestTheSocketServesExactlyThesePublishedMethods(t *testing.T) {
	want := publishedMethods()
	got, err := socket.Publish(connectorrpc.Published(), auditrpc.Published(), handoffrpc.Published())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("published methods = %v, %v", got, err)
	}
	for name, required := range want {
		for _, served := range append([]string{name}, required...) {
			if !slices.Contains(wire.MethodNames(), served) {
				t.Error("published beside the contract", served)
			}
		}
	}
	// The socket serves what a slot has of the connector's session, and no more.
	slot, err := container.SlotConnectorCalls[*connectorParts](nil, nil)
	if err != nil || len(slot) != 1 {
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

// mutations is the root's mutation owner as the connector reads it now.
func (s *computerConnector) mutations() *SettingsMutationIngress {
	return s.root.mutations
}

// connectorEndpoint is the listener a connector serves, as these tests hold it.
type connectorEndpoint = clientport.ConnectorTransport

// Aggregate source fixture: real connector/execution/workspace policy, injected
// journal publication, endpoint and filesystem. No native/socket/MCP acceptance.
type connectorJournalFixture struct {
	*settingsStoreFixture
	publications int
	withdrawals  int
	lost         bool
	// preAdmitErr is a refusal the journal returns before it attempts Admit;
	// readbackErr is a failure after Admit already committed the participant.
	preAdmitErr error
	readbackErr error
	// onPublish observes the exact launch the connector publishes.
	onPublish func(computercapabilityport.ConnectorLaunch)
}

func (j *connectorJournalFixture) PublishConnector(ctx context.Context, in computercapabilityport.ConnectorLaunch) (computercapabilityport.ConnectorPublication, error) {
	j.publications++
	if j.onPublish != nil {
		j.onPublish(in)
	}
	if j.preAdmitErr != nil {
		return computercapabilityport.ConnectorPublication{}, j.preAdmitErr
	}
	p, err := j.Admit(ctx, repoport.AdmitParticipantParams{
		Revision:    j.revision,
		Admission:   in.Admission,
		Participant: in.Participant,
	})
	if err != nil {
		return computercapabilityport.ConnectorPublication{}, err
	}
	if j.readbackErr != nil {
		return computercapabilityport.ConnectorPublication{}, j.readbackErr
	}
	if j.lost {
		return computercapabilityport.ConnectorPublication{}, errors.New("lost publication response")
	}
	return computercapabilityport.ConnectorPublication{
		Revision:          j.revision,
		OriginalPublished: true,
		Participant:       p.Clone(),
		Approval:          j.approval.Clone(),
	}, nil
}

func (j *connectorJournalFixture) ResumeConnector(ctx context.Context, in computercapabilityport.ConnectorLaunch) (computercapabilityport.ConnectorPublication, error) {
	var out computercapabilityport.ConnectorPublication
	err := j.WithSnapshot(ctx, repoport.WithSnapshotParams{
		ParticipantID: in.Participant.ParticipantID,
		Inspect: func(v authority.Snapshot) error {
			if v.Participant == nil || v.Approval == nil {
				return errors.New("fixture participant not live")
			}
			out = computercapabilityport.ConnectorPublication{
				Revision:    j.revision,
				Participant: v.Participant.Clone(),
				Approval:    v.Approval.Clone(),
			}
			return nil
		},
	})
	return out, err
}

func (j *connectorJournalFixture) WithdrawConnector(_ context.Context, id string) error {
	j.withdrawals++
	j.Grants.RevokeParticipant(id)
	return nil
}

// WithdrawConnectorForStop is the original Stop's withdrawal; it withdraws
// as WithdrawConnector does.
func (j *connectorJournalFixture) WithdrawConnectorForStop(ctx context.Context, params computercapabilityport.WithdrawConnectorForStopParams) error {
	id := params.ParticipantID

	return j.WithdrawConnector(ctx, id)
}

// connectorStopParent is the one original Stop parent the fixtures' validator
// admits; an original-stop Close names it.
const connectorStopParent = "parent"

type connectorOriginalStopFixture struct{}

func (connectorOriginalStopFixture) ValidateOriginalStopConnector(_ context.Context, p repoport.ValidateOriginalStopConnectorParams) error {
	if p.ParentID != connectorStopParent {
		return errors.New("foreign original stop parent")
	}
	return nil
}

// Open attempts are bounded per recent window; the session service owns it.
const (
	connectorOpenBurst  = 32
	connectorOpenWindow = 10 * time.Minute
)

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
	guard *publicationcap.Guard
	start int64
}

// connectorKeptGuard is the host guard of s's last slot opened through the
// fixtures, or nil when there is none. A guard kept from an earlier start
// than the endpoint's latest fails the test and reads nil.
func connectorKeptGuard(s *computerConnector) *publicationcap.Guard {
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
	return guard == nil || guardFree(guard, 2*time.Second)
}

// guardFree reports whether a check of guard passes its gate within the given time.
func guardFree(guard *publicationcap.Guard, within time.Duration) bool {
	passed := make(chan struct{})
	go func() {
		_ = guard.WithConnectorCurrent(context.Background(), computercapabilityport.WithConnectorCurrentParams{
			Host:    connector.Host{},
			Inspect: func(bool) error { return nil },
		})
		close(passed)
	}()
	select {
	case <-passed:
		return true
	case <-time.After(within):
		return false
	}
}

// guardWaits waits until a call of the named method of a guard is parked on the
// guard's gate.
func guardWaits(t *testing.T, method string) {
	t.Helper()
	stacks := make([]byte, 1<<20)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		for _, stack := range strings.Split(string(stacks[:runtime.Stack(stacks, true)]), "\n\n") {
			state, frames, _ := strings.Cut(stack, "\n")
			if strings.Contains(state, "[sync.Mutex.Lock") && strings.Contains(frames, "publication.(*Guard)."+method+"(") {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s never waited for the guard", method)
		}
	}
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
	e.guard.Store(&connectorKeptGuardOf{
		guard: connectorSlotHandle(t, s).Attachment().Guard,
		start: e.keptStart,
	})
	return out
}

// openUncertain opens through s while the launch publication's
// acknowledgement is lost: Open fails with the publication unknown and leaves
// its slot installed and startup-uncertain. The wire Open result kept is the
// one the published launch carried.
func (e *connectorEndpointFixture) openUncertain(t *testing.T, s *computerConnector, operation string, in wire.ComputerConnectorOpen) *wire.ComputerConnectorOpened {
	t.Helper()
	composed := "/private/tmp/lifecycle"
	in.LifecycleRoot = &composed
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
func (e *connectorEndpointFixture) opened(t *testing.T) connector.Opened {
	t.Helper()
	return mapping.OpenedFromWire(*e.current(t))
}

func (e *connectorEndpointFixture) PublishLaunch(_ context.Context, data []byte) (*clientport.PublishLaunchResult, error) {
	e.published = append([]byte(nil), data...)
	digest := sha256.Sum256(data)
	if e.afterPublish != nil && e.publishErr == nil {
		e.afterPublish(e.published)
	}
	return &clientport.PublishLaunchResult{
		File:   filepath.Join(filepath.Dir(e.value.SocketPath), "computer-go-launch.json"),
		Digest: hex.EncodeToString(digest[:]),
	}, e.publishErr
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
	r := &connectorUnadmittedReaders{
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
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

// Open's tail after the launch publication must not write slot state that
// handlers read without the admission. Run under -race: the mutation read
// handler copies the opened execution, and the original Go launch file makes
// the endpoint reachable before Open returns.
func TestComputerConnectorOpenTailDoesNotRaceUnadmittedMutationReads(t *testing.T) {
	s, access, _, endpoint, in := newConnectorFixture(t)
	access.approval.Capabilities = []authority.Capability{authority.List, authority.Read, authority.Write}
	access.approval.Workspaces[0].Access = authority.WriteAccess
	access.PutApproval(access.approval)
	in.Publication = s.root.approve(access.approval)
	deps, _, _ := chatMutationDependencies()
	var err error
	if s.root.mutations, err = settingsMutations(s.root, deps); err != nil {
		t.Fatal(err)
	}
	composed := "/private/tmp/lifecycle"
	in.LifecycleRoot = &composed
	var readers *connectorUnadmittedReaders
	endpoint.afterPublish = func(published []byte) {
		readers = startConnectorUnadmittedReaders(published, func(published []byte) {
			var contract struct {
				Opened wire.ComputerConnectorOpened `json:"opened"`
			}
			if json.Unmarshal(published, &contract) != nil {
				return
			}
			read := wire.ComputerConnectorMutationRead{
				Execution:    contract.Opened.Execution,
				CallId:       "read-call",
				OperationId:  "missing-operation",
				WorkspaceId:  "work",
				RelativePath: "note.md",
			}
			body, _ := json.Marshal(read)
			_, _ = endpoint.methods["computer.workspace.mutation.read"].Handle(context.Background(), envelope.Request{
				RequestID: "request",
				Body:      body,
			})
		})
	}
	out, err := s.Open(context.Background(), "open", in)
	calls := readers.join(t)
	if err != nil || out == nil || out.LaunchFile == nil || calls == 0 {
		t.Fatal("open with a reachable endpoint", out, err, calls)
	}
}

func TestComputerConnectorPublishesExactLaunchBeforeHostReply(t *testing.T) {
	for _, lost := range []bool{false, true} {
		s, _, _, endpoint, input := newConnectorFixture(t)
		composed := "/private/tmp/lifecycle"
		input.LifecycleRoot = &composed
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
		}
		if json.Unmarshal(endpoint.published, &contract) != nil || contract.Schema != "farol-go-connector/1" || contract.LifecycleRoot != composed || contract.Opened.Endpoint != out.Endpoint || contract.Opened.Execution != out.Execution || contract.Opened.LaunchFile != nil {
			t.Fatal("crossed private launch envelope")
		}
	}
}

func (e *connectorEndpointFixture) Endpoint() connector.Endpoint {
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
	return newClockedConnectorFixture(t, func(now clock.Clock) clock.Clock { return now })
}

// newClockedConnectorFixture is newConnectorFixture whose connector is composed
// with the clock that clocked returns for the store's.
func newClockedConnectorFixture(t *testing.T, clocked func(clock.Clock) clock.Clock) (*computerConnector, *connectorJournalFixture, *workspacefixture.Settings, *connectorEndpointFixture, wire.ComputerConnectorOpen) {
	t.Helper()
	return composeConnectorFixture(t, clocked, systemclock.System{})
}

// newTimedConnectorFixture is newConnectorFixture whose renewal runs on timers.
func newTimedConnectorFixture(t *testing.T, timers clientport.Timers) (*computerConnector, *connectorJournalFixture, *workspacefixture.Settings, *connectorEndpointFixture, wire.ComputerConnectorOpen) {
	t.Helper()
	return composeConnectorFixture(t, func(now clock.Clock) clock.Clock { return now }, timers)
}

func composeConnectorFixture(t *testing.T, clocked func(clock.Clock) clock.Clock, timers clientport.Timers) (*computerConnector, *connectorJournalFixture, *workspacefixture.Settings, *connectorEndpointFixture, wire.ComputerConnectorOpen) {
	t.Helper()
	composed, store, native, request := settingsFixture(t)
	store.PutApproval(store.approval)
	j := &connectorJournalFixture{settingsStoreFixture: store}
	e := &connectorEndpointFixture{t: t}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := composeTimedConnector(ctx, composed, j, clocked(store.clock), timers, func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
		e.starts.Add(1)
		e.value = wire.ComputerConnectorEndpoint{
			Binding:    b,
			SocketPath: "/private/tmp/fixture.sock",
			Token:      strings.Repeat("a", 64),
		}
		e.methods = methods
		return e, nil
	}, connectorOriginalStopFixture{}, store)
	if err != nil {
		t.Fatal(err)
	}
	s.endBackend = cancel
	connectorEndpoints.Store(s, e)
	t.Cleanup(func() { connectorEndpoints.Delete(s) })
	return s, j, native, e, wire.ComputerConnectorOpen{
		Publication:         request.Publication,
		RuntimeId:           "runtime",
		ConnectorGeneration: "9007199254740993",
		LaunchDigest:        strings.Repeat("b", 64),
	}
}

// connectorSlotUsable reports whether s has a usable current slot, read
// through the admission by the original Stop's binding read. No slot, a
// closing slot and a startup-uncertain one all read false; the session test
// TestCurrentStopBindingRefusesEveryIncompleteSlot tells them apart.
func connectorSlotUsable(s *computerConnector) bool {
	_, err := s.CurrentStopBinding(context.Background())
	return err == nil
}

// connectorShutdownKeepsUncertainty reports whether s keeps a slot that is
// not usable and whose Shutdown reports the unknown startup; it shuts s down.
// The session test TestOpenFailuresAfterPublicationAreUnknown pins the
// installed startup-uncertain slot itself.
func connectorShutdownKeepsUncertainty(s *computerConnector) bool {
	return !connectorSlotUsable(s) && s.Shutdown() != nil
}

// connectorSlot is one connector incarnation of a composed root.
type connectorSlot = sessioncap.Slot[*connectorParts]

// connectorSlotHandle is the usable current slot, read under the session's
// admission. Never read slot state through it. Use it only to pass a slot into
// boot wiring or to reach the boot parts it needs (owner, guard, route).
func connectorSlotHandle(t *testing.T, s *computerConnector) *connectorSlot {
	t.Helper()
	release, err := s.hold(context.Background())
	if err != nil {
		t.Fatal("no usable current slot", err)
	}
	defer release()
	current := reflect.ValueOf(s.Service).Elem().FieldByName("current")
	if current.IsNil() || current.Elem().FieldByName("closing").Bool() || current.Elem().FieldByName("startupUncertain").Bool() {
		t.Fatal("no usable current slot")
	}
	return (*connectorSlot)(current.UnsafePointer())
}

// connectorListFixture lists the approved workspace through the socket
// methods the slot's start received.
func connectorListFixture(t *testing.T, methods map[string]envelope.Method, out *wire.ComputerConnectorOpened) *envelope.Outcome {
	t.Helper()
	e := out.Execution
	in := wire.ComputerListRequest{
		OwnerId:       e.OwnerId,
		SessionId:     e.SessionId,
		TaskId:        e.TaskId,
		TaskEpoch:     e.TaskEpoch,
		ParticipantId: e.ParticipantId,
		TurnId:        e.TurnId,
		Generation:    e.Generation,
		CallId:        "list",
		WorkspaceId:   "work",
		RelativePath:  ".",
	}
	return computerInvoke(t, methods["computer.workspace.list"], in)
}

func TestComputerConnectorUsesSameOwnerWithoutChat(t *testing.T) {
	s, j, native, endpoint, in := newConnectorFixture(t)
	out := connectorOpen(t, s, "open", in)
	if out.Endpoint.Binding.ConnectorGeneration != in.ConnectorGeneration || out.AdmissionOperationId != "open" || j.publications != 1 {
		t.Fatal("crossed admission")
	}
	route := connectorSlotHandle(t, s).Attachment().Route
	if value := connectorListFixture(t, endpoint.methods, out); value.Status != "ok" || native.Calls != 1 {
		t.Fatal("list did not reach selected owner", value)
	}
	if _, err := connectorSlotHandle(t, s).Attachment().Owner.Reconnect(context.Background()); err != nil || connectorSlotHandle(t, s).Attachment().Route != route {
		t.Fatal("reconnect replaced route", err)
	}
	if _, err := s.Open(context.Background(), "duplicate", in); err == nil || j.publications != 1 {
		t.Fatal("second owner admitted")
	}
	closed, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding})
	if err != nil || !closed.Closed || endpoint.closes != 1 || j.withdrawals != 0 || connectorSlotUsable(s) {
		t.Fatal("unsettled close", err)
	}
	// The Close released the participant; Shutdown revokes it, once.
	if err := s.Shutdown(); err != nil || endpoint.closes != 1 || j.withdrawals != 1 {
		t.Fatal("shutdown replayed")
	}
	s.root.requireUnshared(t, out.Execution.TaskId, out.Execution.TurnId)
}

// A list whose caller gives up while the real guard waits for its gate is a
// plain refusal, and the connector keeps serving. A host lost during the same
// wait still ends the connector.
func TestComputerConnectorSurvivesACancelledGuardWait(t *testing.T) {
	for _, lost := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "host current",
			true:  "host lost",
		}[lost], func(t *testing.T) {
			s, _, native, endpoint, in := newConnectorFixture(t)
			out := connectorOpen(t, s, "open", in)
			e := out.Execution
			body := wire.ComputerListRequest{
				OwnerId:       e.OwnerId,
				SessionId:     e.SessionId,
				TaskId:        e.TaskId,
				TaskEpoch:     e.TaskEpoch,
				ParticipantId: e.ParticipantId,
				TurnId:        e.TurnId,
				Generation:    e.Generation,
				CallId:        "cancelled",
				WorkspaceId:   "work",
				RelativePath:  ".",
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			// A check of its own holds the guard until the test lets it go.
			guard, release := connectorKeptGuard(s), make(chan struct{})
			letGo := sync.OnceFunc(func() { close(release) })
			defer letGo()
			held := make(chan struct{})
			go func() {
				_ = guard.WithConnectorCurrent(context.Background(), computercapabilityport.WithConnectorCurrentParams{
					Host: connector.Host{},
					Inspect: func(bool) error {
						close(held)
						<-release
						return nil
					},
				})
			}()
			<-held
			if lost {
				// It waits before the list does, so the list finds the slot closed.
				go guard.Close()
				guardWaits(t, "Close")
			}
			done := connectorGateCall(ctx, endpoint.methods["computer.workspace.list"], "", body)
			guardWaits(t, "WithConnectorCurrent")
			cancel()
			letGo()
			got := connectorGateResultOf(t, "cancelled list", done)
			if got.err != nil || got.out == nil || got.out.Status != "refused" || (got.out.Code == "WORKSPACE_REQUEST_CANCELLED") == lost || native.Calls != 0 {
				t.Fatal("cancelled list", got.out, got.err, native.Calls)
			}
			if value := connectorListFixture(t, endpoint.methods, out); (value.Status == "ok") == lost {
				t.Fatal("next list", value)
			}
		})
	}
}

func TestComputerConnectorRejectsLateAuthorityAndLostPublication(t *testing.T) {
	for _, mode := range []string{"before", "during", "disclosure", "lost", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			s, j, native, endpoint, in := newConnectorFixture(t)
			switch mode {
			case "before":
				s.root.rootState().Withdraw()
			case "during":
				j.afterAdmit = func() { s.root.rootState().Withdraw() }
			case "disclosure":
				native.After = func() { s.root.rootState().Withdraw() }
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
				if value := connectorListFixture(t, endpoint.methods, out); value.Status == "ok" {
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
	out := connectorOpen(t, s, "open", in)
	owner := connectorSlotHandle(t, s).Attachment().Owner
	endpoint.fail = true
	if _, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding}); err == nil {
		t.Fatal("unknown close accepted")
	}
	if _, err := owner.Reconnect(context.Background()); err == nil {
		t.Fatal("close retained positive authority")
	}
	if err := s.Shutdown(); err == nil || endpoint.closes != 1 || j.withdrawals != 1 {
		t.Fatal("shutdown replayed unknown close")
	}
	if _, err := s.Open(context.Background(), "new", in); err == nil {
		t.Fatal("unknown slot replaced")
	}
}

func TestComputerConnectorShutdownBoundsBusyStart(t *testing.T) {
	s, _, _, endpoint, in := newConnectorFixture(t)
	entered, release := make(chan struct{}), make(chan struct{})
	s.Dial = func(_ context.Context, b wire.ComputerConnectorBinding, _ map[string]envelope.Method) (connectorEndpoint, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{
			Binding:    b,
			SocketPath: "/private/tmp/fixture.sock",
			Token:      strings.Repeat("a", 64),
		}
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
	if err := s.Capability.Settle(ctx, s.Log.Close); err == nil {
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

// Open attempts are bounded by a recent window, not by the backend lifetime:
// sequential Open/Close cycles keep working, while a burst inside one window is
// still refused before any operation claim or publication IO.
func TestComputerConnectorOpenBoundsRecentAttemptsNotLifetime(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	now := s.Clock.(*computerClockFixture)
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
		now.now = now.now.Add(connectorOpenWindow / connectorOpenBurst)
		if err := cycle(i); err != nil {
			t.Fatalf("open %d after %d earlier cycles: %v", i, i, err)
		}
	}
	// Every later cycle resumes the participant the first one published.
	if j.publications != 1 || endpoint.closes != cycles || j.withdrawals != 0 {
		t.Fatalf("publications=%d closes=%d withdrawals=%d", j.publications, endpoint.closes, j.withdrawals)
	}
	// A burst: the window's full allowance succeeds, the next attempt is refused
	// before it claims its operation ID or publishes anything.
	now.now = now.now.Add(connectorOpenWindow)
	for i := range connectorOpenBurst {
		if err := cycle(cycles + i); err != nil {
			t.Fatalf("burst open %d: %v", i, err)
		}
	}
	publications := j.publications
	if _, err := s.Open(context.Background(), "storm", in); err == nil || j.publications != publications || operationClaimed(s.root, "storm") || connectorSlotUsable(s) {
		t.Fatal("burst beyond the window allowance admitted an Open", err)
	}
	now.now = now.now.Add(connectorOpenWindow)
	if err := cycle(cycles + connectorOpenBurst); err != nil {
		t.Fatal("Open refused after the window passed", err)
	}
}

// Characterization of the connector's single admission (effects) gate. It pins
// what every operation that reads the current slot does while another operation
// holds the gate, so a later move of that gate must preserve it.
type connectorGateResult struct {
	out *envelope.Outcome
	err error
}

func connectorGateCall(ctx context.Context, method envelope.Method, operation string, body any) <-chan connectorGateResult {
	done := make(chan connectorGateResult, 1)
	go func() {
		raw, err := json.Marshal(body)
		if err != nil {
			done <- connectorGateResult{err: err}
			return
		}
		out, err := method.Handle(ctx, envelope.Request{
			RequestID:   "gate-" + operation,
			OperationID: operation,
			Body:        raw,
		})
		done <- connectorGateResult{
			out: out,
			err: err,
		}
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
	var failure *domain.WorkspaceFailure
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
	opened := connectorOpen(t, s, "open", in)
	methods := s.Methods()
	methods["open"], methods["close"] = connectorOpening(s), connectorClosing(s)
	binding := opened.Endpoint.Binding
	type operation struct {
		name   string
		method string
		id     string
		body   any
	}
	health := operation{"health", "computer.connector.health", "", wire.ComputerConnectorHealthRequest{
		Binding:            binding,
		ExpectedInstanceId: binding.RuntimeId,
	}}
	polling := operation{"polling", "computer.connector.polling", "", wire.ComputerConnectorPollingRequest{Binding: binding}}
	reopen := operation{"second open", "open", "open-again", in}
	parent := connectorStopParent
	closing := operation{"close", "close", "close", wire.ComputerConnectorClose{
		Binding:            binding,
		OriginalStopParent: &parent,
	}}
	var release func()
	hold := func() {
		t.Helper()
		var err error
		if release, err = s.hold(context.Background()); err != nil {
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
		release()
		if endpoint.closes != 0 || j.withdrawals != 0 || j.publications != 1 {
			t.Fatalf("%s changed the slot while refused", op.name)
		}
	}
	// With a live context each waiter proceeds after release, in this order.
	for _, op := range []operation{health, polling} {
		hold()
		done := connectorGateQueue(t, op.name, func() <-chan connectorGateResult {
			return connectorGateCall(context.Background(), methods[op.method], op.id, op.body)
		})
		release()
		connectorGateRequireOK(t, op.name, connectorGateResultOf(t, op.name, done))
	}
	// The remaining entry points that read the current slot. A cancelled waiter
	// returns the refusal its method gives for an ended context and changes
	// nothing the ports or the owner see; with a live context it completes
	// after release, so the slot is still current and open. The session test
	// TestAnOperationRefusesAWaiterWhoseContextEndsWithTheServiceRefusal pins
	// that such a waiter never takes the admission.
	state := func() string {
		return fmt.Sprint(endpoint.closes, j.publications, j.withdrawals, native.Calls)
	}
	handler := func(method envelope.Method, operation string, body any) func(context.Context) connectorGateResult {
		return func(ctx context.Context) connectorGateResult {
			raw, err := json.Marshal(body)
			if err != nil {
				return connectorGateResult{err: err}
			}
			out, err := method.Handle(ctx, envelope.Request{
				RequestID:   "gate",
				OperationID: operation,
				Body:        raw,
			})
			return connectorGateResult{
				out: out,
				err: err,
			}
		}
	}
	const (
		refusedUnavailable = "outcome refused COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
		failedUnavailable  = "failure COMPUTER_AUTHORITY_STORE_UNAVAILABLE"
		succeeded          = "outcome ok "
	)
	connectorGateExercise(t, s, "host verification observation", state, handler(methods["computer.connector.verification"], "", wire.ComputerConnectorVerificationQuery{Binding: binding}), refusedUnavailable, succeeded)
	connectorGateExercise(t, s, "socket verification observation", state, handler(endpoint.methods["computer.connector.verification"], "", wire.ComputerConnectorVerificationQuery{Binding: binding}), refusedUnavailable, succeeded)
	stop := func(ctx context.Context) connectorGateResult {
		_, err := s.CurrentStopBinding(ctx)
		return connectorGateErr(err)
	}
	connectorGateExercise(t, s, "current stop binding", state, stop, failedUnavailable, succeeded)
	hold()
	done := connectorGateQueue(t, closing.name, func() <-chan connectorGateResult {
		return connectorGateCall(context.Background(), methods[closing.method], closing.id, closing.body)
	})
	release()
	closed := connectorGateResultOf(t, closing.name, done)
	connectorGateRequireOK(t, closing.name, closed)
	if endpoint.closes != 1 {
		t.Fatal("close after release left the slot")
	}
	endpoint.live = false
	// The original close acknowledgement is verifiable only with no current
	// slot, by the digest of the exact reply bytes.
	sum := sha256.Sum256(closed.out.Data)
	verifyClose := func(ctx context.Context) connectorGateResult {
		return connectorGateErr(s.VerifyOriginalClose(ctx, computercapabilityport.OriginalClose{
			ParentID:          connectorStopParent,
			OperationID:       "close",
			ReceiptDigest:     hex.EncodeToString(sum[:]),
			BackendGeneration: "backend",
			RuntimeID:         "runtime",
		}))
	}
	closedState := func() string {
		return fmt.Sprint(endpoint.closes, j.withdrawals, j.publications)
	}
	connectorGateExercise(t, s, "original close verification", closedState, verifyClose, failedUnavailable, succeeded)
	hold()
	done = connectorGateQueue(t, reopen.name, func() <-chan connectorGateResult {
		return connectorGateCall(context.Background(), methods[reopen.method], reopen.id, reopen.body)
	})
	release()
	connectorGateRequireOK(t, reopen.name, connectorGateResultOf(t, reopen.name, done))
	if j.publications != 2 {
		t.Fatal("second open after release did not publish")
	}
}

func connectorGateErr(err error) connectorGateResult {
	if err != nil {
		return connectorGateResult{err: err}
	}
	return connectorGateResult{out: &envelope.Outcome{Status: "ok"}}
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
	release, err := s.hold(context.Background())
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
	if release, err = s.hold(context.Background()); err != nil {
		t.Fatal(err)
	}
	done = connectorGateQueue(t, name, func() <-chan connectorGateResult { return run(context.Background()) })
	release()
	if class := connectorGateClass(connectorGateResultOf(t, name, done)); class != wantOK {
		t.Fatalf("%s after release: %s, want %s", name, class, wantOK)
	}
}

// Shutdown cancels the lifetime first, so the slot is no longer current before
// it waits for the admission, and retires the slot only once the admission is
// free. A shutdown whose own context ends while waiting retires nothing.
func TestComputerConnectorShutdownCancelsLifetimeThenWaitsForAdmission(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	connectorOpen(t, s, "open", in)
	guard, host := connectorSlotHandle(t, s).Attachment().Guard, connectorSlotHandle(t, s).Host()
	current := func() bool {
		var live bool
		if err := guard.WithConnectorCurrent(context.Background(), computercapabilityport.WithConnectorCurrentParams{
			Host:    host,
			Inspect: func(value bool) error { live = value; return nil },
		}); err != nil {
			t.Fatal(err)
		}
		return live
	}
	if !current() || s.Lifetime.Err() != nil {
		t.Fatal("fixture slot is not current")
	}
	// While the admission is held only the ports can be read; once it is free,
	// the slot reads usable until Shutdown retires it.
	retired := func() bool { return endpoint.closes != 0 || j.withdrawals != 0 }
	for _, mode := range []string{"context ends", "admission freed"} {
		release, err := s.hold(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		done := connectorGateQueue(t, "shutdown "+mode, func() <-chan connectorGateResult {
			result := make(chan connectorGateResult, 1)
			go func() { result <- connectorGateErr(s.Capability.Settle(ctx, s.Log.Close)) }()
			return result
		})
		// Blocked in the admission, yet the lifetime is already cancelled and
		// the slot is no longer current; nothing is retired.
		if s.Lifetime.Err() == nil || current() || retired() {
			t.Fatalf("%s: shutdown did not cancel first and leave the slot for the admission", mode)
		}
		if mode == "context ends" {
			cancel()
			if class := connectorGateClass(connectorGateResultOf(t, mode, done)); class != "failure COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
				t.Fatalf("%s: %s", mode, class)
			}
			release()
			if retired() || !connectorSlotUsable(s) {
				t.Fatalf("%s: a cancelled shutdown retired the slot", mode)
			}
			continue
		}
		release()
		if class := connectorGateClass(connectorGateResultOf(t, mode, done)); class != "outcome ok " {
			t.Fatalf("%s: %s", mode, class)
		}
		cancel()
		if connectorSlotUsable(s) || endpoint.closes != 1 || j.withdrawals != 1 {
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
	in.Publication = s.root.approve(access.approval)
	deps, journal, native := chatMutationDependencies()
	// The shared doubles are single-threaded; the start window queues several
	// mutations that run concurrently once Open releases the gate.
	deps.Repository, deps.Native = &serialMutationJournal{chatMutationJournal: journal}, &serialMutationNative{chatMutationNative: native}
	var err error
	if s.root.mutations, err = settingsMutations(s.root, deps); err != nil {
		t.Fatal(err)
	}
	var selections atomic.Int32
	s.root.processes = shellDouble(func(context.Context, computercapabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		selections.Add(1)
		return nil, nil, errors.New("fixture has no shell producer")
	})
	var launched computercapabilityport.ConnectorLaunch
	access.onPublish = func(launch computercapabilityport.ConnectorLaunch) { launched = launch }
	id := func(n int) string { return fmt.Sprintf("%032x", n) }
	digest := strings.Repeat("d", 64)
	type probeCall struct {
		operation string
		body      any
	}
	probesFor := func(b wire.ComputerConnectorBinding, e wire.ComputerConnectorExecution) map[string]probeCall {
		return map[string]probeCall{
			"computer.workspace.write": {id(10), wire.ComputerConnectorWrite{
				Execution:    e,
				CallId:       "call",
				WorkspaceId:  "work",
				RelativePath: "note.md",
				Content:      "x",
			}},
			"computer.workspace.edit": {id(11), wire.ComputerConnectorEdit{
				Execution:      e,
				CallId:         "call",
				WorkspaceId:    "work",
				RelativePath:   "edit.md",
				ExpectedSHA256: digest,
				Edits: []wire.ComputerTextEdit{{
					OldText: "a",
					NewText: "b",
				}},
			}},
			"computer.workspace.remove": {id(12), wire.ComputerConnectorRemove{
				Execution:      e,
				CallId:         "call",
				WorkspaceId:    "work",
				RelativePath:   "remove.md",
				ExpectedSHA256: digest,
			}},
			"computer.workspace.mutation.read": {"", wire.ComputerConnectorMutationRead{
				Execution:    e,
				CallId:       "call",
				WorkspaceId:  "work",
				RelativePath: "unwritten.md",
				OperationId:  id(15),
			}},
			"computer.process.start": {id(13), wire.ComputerConnectorProcessStart{
				Execution:   e,
				CallId:      "call",
				WorkspaceId: new("work"),
				RelativeCwd: ".",
				Command:     "probe",
				Write:       new(false),
			}},
			"computer.process.read": {"", wire.ComputerConnectorProcessRead{
				Execution:    e,
				CallId:       "call",
				OperationId:  id(16),
				Handle:       "handle",
				StdoutOffset: "0",
				StderrOffset: "0",
			}},
			"computer.process.cancel": {id(14), wire.ComputerConnectorProcessCancel{
				Execution:   e,
				CallId:      "call",
				OperationId: id(16),
				Handle:      "handle",
			}},
			"computer.process.list": {"", wire.ComputerConnectorProcessList{
				Execution: e,
				CallId:    "call",
			}},
			"computer.process.input": {id(17), wire.ComputerConnectorProcessInput{
				Execution:   e,
				CallId:      "call",
				OperationId: id(16),
				Handle:      "handle",
				Text:        "x",
			}},
			"computer.connector.verification": {"", wire.ComputerConnectorVerificationQuery{Binding: b}},
		}
	}
	call := func(ctx context.Context, method envelope.Method, p probeCall) connectorGateResult {
		raw, err := json.Marshal(p.body)
		if err != nil {
			t.Error(err)
			return connectorGateResult{}
		}
		out, err := method.Handle(ctx, envelope.Request{
			RequestID:   "window",
			OperationID: p.operation,
			Body:        raw,
		})
		return connectorGateResult{
			out: out,
			err: err,
		}
	}
	type named struct {
		name   string
		result connectorGateResult
	}
	var probes map[string]probeCall
	var used wire.ComputerConnectorExecution
	synchronous := map[string]connectorGateResult{}
	asynchronous := make(chan named, 10)
	s.Dial = func(_ context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
		if connectorAdmissionHeld(s) != 1 {
			t.Error("Open does not hold the admission gate while start runs")
		}
		real := wire.ComputerConnectorExecution{
			OwnerId:       launched.Admission.Identity.OwnerID,
			SessionId:     launched.Admission.Identity.SessionID,
			TaskId:        launched.Admission.Identity.TaskID,
			TaskEpoch:     "1",
			ParticipantId: launched.Participant.ParticipantID,
			TurnId:        launched.TurnCorrelation,
			Generation:    "1",
		}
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
		if connectorAdmissionHeld(s) != 1 {
			t.Error("gate released while start-window requests were queued")
		}
		operations := ledgerSize(s.mutations())
		if operations != 0 || native.calls != 0 || journal.admits != 0 || journal.saves != 0 || selections.Load() != 0 || len(asynchronous) != 0 {
			t.Errorf("an effect happened while the slot was incomplete: operations=%d native=%d admits=%d saves=%d selections=%d answered=%d",
				operations, native.calls, journal.admits, journal.saves, selections.Load(), len(asynchronous))
		}
		endpoint.value = wire.ComputerConnectorEndpoint{
			Binding:    b,
			SocketPath: "/private/tmp/fixture.sock",
			Token:      strings.Repeat("a", 64),
		}
		endpoint.methods = methods
		return endpoint, nil
	}
	opened := connectorOpen(t, s, "open", in)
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
		"computer.workspace.write":         storeRefused,
		"computer.workspace.edit":          storeRefused,
		"computer.workspace.remove":        storeRefused,
		"computer.workspace.mutation.read": storeRefused,
		"computer.connector.verification":  storeRefused,
		"computer.process.start":           processUnknown,
		"computer.process.read":            processUnknown,
		"computer.process.cancel":          processUnknown,
		"computer.process.input":           processUnknown,
		"computer.process.list":            processUnknown,
	}
	// Each queued request then reaches its owner against the finished slot and
	// answers differently from the in-window refusal. The three mutations take
	// effect and the verification query is answered. The approval has no shell
	// and the journal holds no process, so process requests stop at their own
	// refusal after passing the slot check; they cannot succeed here and reach no
	// shell. The refused start keeps its record.
	afterOpen := map[string]string{
		"computer.workspace.write":         "outcome ok ",
		"computer.workspace.edit":          "outcome ok ",
		"computer.workspace.remove":        "outcome ok ",
		"computer.workspace.mutation.read": "outcome refused COMPUTER_MUTATION_OPERATION_NOT_FOUND",
		"computer.connector.verification":  "outcome ok ",
		"computer.process.start":           "outcome refused AUTHORITY_CAPABILITY_DENIED",
		"computer.process.read":            "outcome refused PROCESS_RESULT_UNAVAILABLE",
		"computer.process.cancel":          "outcome refused PROCESS_UNAVAILABLE",
		"computer.process.input":           "outcome refused PROCESS_UNAVAILABLE",
		"computer.process.list":            "outcome refused PROCESS_UNAVAILABLE",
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
	operations := ledgerSize(s.mutations())
	if operations != 4 || native.calls != 3 || journal.admits != 3 || journal.saves != 3 || selections.Load() != 0 {
		t.Fatalf("after Open: operations=%d native=%d admits=%d saves=%d selections=%d", operations, native.calls, journal.admits, journal.saves, selections.Load())
	}
}

type serialMutationJournal struct {
	mu sync.Mutex
	*chatMutationJournal
}

func (j *serialMutationJournal) AdmitMutation(ctx context.Context, input *mutation.State) (repoport.MutationAdmission, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.chatMutationJournal.AdmitMutation(ctx, input)
}

func (j *serialMutationJournal) SaveMutation(ctx context.Context, input *mutation.State) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.chatMutationJournal.SaveMutation(ctx, input)
}

func (j *serialMutationJournal) LoadMutation(ctx context.Context, key mutation.Identity) (*mutation.State, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.chatMutationJournal.LoadMutation(ctx, key)
}

type serialMutationNative struct {
	mu sync.Mutex
	*chatMutationNative
}

func (n *serialMutationNative) Mutate(ctx context.Context, input clientport.MutateParams) (*mutation.Receipt, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.chatMutationNative.Mutate(ctx, input)
}

// connectorGateCount reports how many goroutines are blocked in select inside
// the connector's one admission (its Enter). It reads goroutine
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
		if strings.Contains(header, "[select") && strings.Contains(g, "computer/app/capabilities/admission.(*Capability).Enter(") {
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
	release, err := s.hold(ctx)
	if err != nil {
		return 1
	}
	release()
	return 0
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
	var failure *domain.WorkspaceFailure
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
		name   string
		body   string
		digest string
		open   func(*testing.T) *computerConnector
	}{
		{"no ledger", `{"recovery":"unavailable","binding":{"buildId":"golden-build","profileId":"profile","backendGeneration":"backend","runtimeId":"runtime","connectorGeneration":"9007199254740993"},"closed":true}`,
			"c3c10baf8cf853549fc54390c7d3b69da0dce61d1a8b11f2abfb9e6483cffe41", func(t *testing.T) *computerConnector {
				s, _, _, _, in := newConnectorFixture(t)
				connectorOpen(t, s, "open", in)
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
			parent := connectorStopParent
			closed, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{
				Binding:            connectorEndpointOf(t, s).current(t).Endpoint.Binding,
				OriginalStopParent: &parent,
			})
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(closed)
			if err != nil || string(raw) != test.body {
				t.Fatalf("close acknowledgement bytes changed: %s %v", raw, err)
			}
			if sum := sha256.Sum256(raw); hex.EncodeToString(sum[:]) != test.digest {
				t.Fatalf("close acknowledgement digest changed: %x", sum)
			}
			// The original stop parent is the validator's; the comparison
			// itself is pinned against the golden literal.
			if err := s.VerifyOriginalClose(context.Background(), computercapabilityport.OriginalClose{
				ParentID:          connectorStopParent,
				OperationID:       "close",
				ReceiptDigest:     test.digest,
				BackendGeneration: "backend",
				RuntimeID:         "runtime",
			}); err != nil {
				t.Fatal("golden digest not accepted", err)
			}
			flipped := []byte(test.digest)
			flipped[0] ^= 1
			if err := s.VerifyOriginalClose(context.Background(), computercapabilityport.OriginalClose{
				ParentID:          connectorStopParent,
				OperationID:       "close",
				ReceiptDigest:     string(flipped),
				BackendGeneration: "backend",
				RuntimeID:         "runtime",
			}); err == nil {
				t.Fatal("altered digest accepted")
			}
		})
	}
}

// connectorOpening and connectorClosing are the Open and the Close that the owner
// of the connector's starts asks in this process, shaped as the outcome of a
// method: these tests hold them beside the methods of the same slot.
func connectorOpening(s *computerConnector) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.ComputerConnectorOpen
		if r.OperationID == "" || !connectorBody(r, "ComputerConnectorOpen", &in) {
			return envelope.InvalidRequest()
		}
		return envelope.Result(s.Open(ctx, r.OperationID, in))
	}}
}

func connectorClosing(s *computerConnector) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var in wire.ComputerConnectorClose
		if r.OperationID == "" || !connectorBody(r, "ComputerConnectorClose", &in) {
			return envelope.InvalidRequest()
		}
		closed, err := s.Close(ctx, r.OperationID, in)
		return envelope.Result(closed, err)
	}}
}

// connectorBody admits one body as strict JSON of the closed wire shape.
func connectorBody(r envelope.Request, shape string, in any) bool {
	return ipc.ValidateJSON(r.Body) == nil && wire.Validate(shape, r.Body) == nil && json.Unmarshal(r.Body, in) == nil
}

// connectorRegistry lists each method name with its Concurrent flag, sorted.
func connectorRegistry(methods map[string]envelope.Method) []string {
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
	if s.root.mutations, err = settingsMutations(s.root, deps); err != nil {
		t.Fatal(err)
	}
	s.root.processes = shellDouble(func(context.Context, computercapabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		return nil, nil, errors.New("fixture has no shell producer")
	})
	host := []string{
		"computer.connector.health concurrent=false",
		"computer.connector.polling concurrent=false",
		"computer.connector.verification concurrent=false",
	}
	if got := connectorRegistry(s.Methods()); !slices.Equal(got, host) {
		t.Fatalf("host registry changed:\n%s", strings.Join(got, "\n"))
	}
	connectorOpen(t, s, "open", in)
	t.Cleanup(func() { _ = s.Shutdown() })
	sock := []string{
		"computer.connector.verification concurrent=false",
		"computer.process.cancel concurrent=true",
		"computer.process.input concurrent=true",
		"computer.process.list concurrent=true",
		"computer.process.read concurrent=true",
		"computer.process.start concurrent=true",
		"computer.workspace.bootstrap concurrent=false",
		"computer.workspace.catalogue concurrent=false",
		"computer.workspace.edit concurrent=true",
		"computer.workspace.list concurrent=false",
		"computer.workspace.mutation.read concurrent=true",
		"computer.workspace.read concurrent=false",
		"computer.workspace.remove concurrent=true",
		"computer.workspace.search concurrent=false",
		"computer.workspace.write concurrent=true",
	}
	if got := connectorRegistry(endpoint.methods); !slices.Equal(got, sock) {
		t.Fatalf("socket registry changed:\n%s", strings.Join(got, "\n"))
	}
}

// Wire pins for the connector session methods: each refuses a malformed body,
// an unknown field and the wrong presence of an operation ID with exactly the
// invalid-request outcome, and answers one well-formed request with ok and
// its wire state. The before-publication Open refusal is pinned by
// TestComputerConnectorConstructorRefusalDoesNotPoisonRetirement.
func TestConnectorSessionMethodsPinTheirWireOutcomes(t *testing.T) {
	s, _, _, opened := verificationOpen(t)
	sock, host := connectorEndpointOf(t, s).methods, s.Methods()
	now := uint64(s.Clock.Now().UnixMilli())
	binding := opened.Endpoint.Binding
	mustJSON := func(value any) []byte {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	query := mustJSON(wire.ComputerConnectorVerificationQuery{Binding: binding})
	health := mustJSON(healthWireQuery(now, binding))
	polling := mustJSON(wire.ComputerConnectorPollingRequest{
		Binding: binding,
		Samples: pollingSamples(pollingText(1), pollingText(0), pollingText(now-1000)),
	})
	reopen := connectorEndpointOf(t, s).request
	reopen.RuntimeId, reopen.ConnectorGeneration = "pin-runtime", "9007199254740994"
	open := mustJSON(reopen)
	closing := mustJSON(wire.ComputerConnectorClose{Binding: binding})
	type pinned struct {
		name   string
		method envelope.Method
		effect bool
		body   []byte
	}
	methods := []pinned{
		{"open", connectorOpening(s), true, open},
		{"close", connectorClosing(s), true, closing},
		{"health", host["computer.connector.health"], false, health},
		{"polling", host["computer.connector.polling"], false, polling},
		{"host verification", host["computer.connector.verification"], false, query},
		{"socket verification", sock["computer.connector.verification"], false, query},
	}
	invalid := &envelope.Outcome{
		Status: "refused",
		Code:   "invalid_ingress_request",
	}
	for _, m := range methods {
		operation, wrong := "", "pin-operation"
		if m.effect {
			operation, wrong = "pin-operation", ""
		}
		for _, test := range []struct {
			name      string
			operation string
			body      []byte
		}{
			{"malformed body", operation, []byte("{")},
			{"unknown field", operation, append([]byte(`{"pinUnknown":true,`), m.body[1:]...)},
			{"operation ID", wrong, m.body},
		} {
			out, err := m.method.Handle(context.Background(), envelope.Request{
				RequestID:   "pin",
				OperationID: test.operation,
				Body:        test.body,
			})
			if err != nil || !reflect.DeepEqual(out, invalid) {
				t.Fatalf("%s %s = %+v, %v", m.name, test.name, out, err)
			}
		}
	}
	ok := func(m pinned, operation, shape string) json.RawMessage {
		t.Helper()
		out, err := m.method.Handle(context.Background(), envelope.Request{
			RequestID:   "pin",
			OperationID: operation,
			Body:        m.body,
		})
		if err != nil || out == nil || out.Status != "ok" || out.Code != "" || wire.Validate(shape, out.Data) != nil {
			t.Fatalf("%s = %+v, %v", m.name, out, err)
		}
		return out.Data
	}
	ok(methods[2], "", "ComputerConnectorHealthState")
	ok(methods[3], "", "ComputerConnectorPollingState")
	ok(methods[4], "", "ComputerConnectorVerificationState")
	ok(methods[5], "", "ComputerConnectorVerificationState")
	var closed wire.ComputerConnectorClosed
	if json.Unmarshal(ok(methods[1], "pin-close", "ComputerConnectorClosed"), &closed) != nil || closed.Binding != binding || !closed.Closed || closed.Recovery == nil {
		t.Fatal("close result", closed)
	}
	var reopened wire.ComputerConnectorOpened
	if json.Unmarshal(ok(methods[0], "pin-open", "ComputerConnectorOpened"), &reopened) != nil || reopened.Endpoint.Binding.RuntimeId != "pin-runtime" {
		t.Fatal("open result", reopened)
	}
	t.Cleanup(func() { _ = s.Shutdown() })
}

// connectorHeldOpen starts an Open that holds the one production admission
// inside its participant publication until release is closed. It counts the
// endpoint starts of the real composition.
func connectorHeldOpen(t *testing.T, s *computerConnector, j *connectorJournalFixture, in wire.ComputerConnectorOpen) (release chan struct{}, opened <-chan connectorGateResult, starts *atomic.Int32) {
	t.Helper()
	entered := make(chan struct{})
	release = make(chan struct{})
	j.afterAdmit = func() {
		j.afterAdmit = nil
		close(entered)
		<-release
	}
	starts = &atomic.Int32{}
	start := s.Dial
	s.Dial = func(ctx context.Context, b wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
		starts.Add(1)
		return start(ctx, b, methods)
	}
	done := make(chan connectorGateResult, 1)
	go func() {
		out, err := s.Open(context.Background(), "open", in)
		if out == nil {
			done <- connectorGateResult{err: err}
			return
		}
		done <- connectorGateErr(err)
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("Open never reached its publication")
	}
	return release, done, starts
}

// Production wiring: Open holds the one admission ComputerConnector
// constructs for its whole duration. A Close queued behind it waits in that
// same admission and runs only after Open; a waiter whose context ends gets
// no slot and the unchanged refusal. Exact effects: one publication, one
// endpoint start and one endpoint close, which releases the participant.
func TestComputerConnectorProductionAdmissionSerializesCloseBehindOpen(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	release, opened, starts := connectorHeldOpen(t, s, j, in)
	binding := wire.ComputerConnectorBinding{
		BuildId:             BuildID,
		ProfileId:           "profile",
		BackendGeneration:   "backend",
		RuntimeId:           in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration,
	}
	method := connectorClosing(s)
	closing := connectorGateQueue(t, "close behind open", func() <-chan connectorGateResult {
		return connectorGateCall(context.Background(), method, "close", wire.ComputerConnectorClose{Binding: binding})
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancelled := connectorGateQueue(t, "cancelled close", func() <-chan connectorGateResult {
		return connectorGateCall(ctx, method, "cancelled-close", wire.ComputerConnectorClose{Binding: binding})
	})
	stop := connectorGateQueue(t, "stop binding behind open", func() <-chan connectorGateResult {
		result := make(chan connectorGateResult, 1)
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		go func() {
			defer stopCancel()
			_, err := s.CurrentStopBinding(stopCtx)
			result <- connectorGateErr(err)
		}()
		return result
	})
	cancel()
	connectorGateRequireUnavailable(t, "cancelled close", connectorGateResultOf(t, "cancelled close", cancelled))
	if class := connectorGateClass(connectorGateResultOf(t, "stop binding behind open", stop)); class != "failure COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
		t.Fatal("stop binding passed the held admission:", class)
	}
	if endpoint.closes != 0 || j.withdrawals != 0 || starts.Load() != 0 || j.publications != 1 {
		t.Fatal("a waiter acted while Open held the admission")
	}
	close(release)
	if class := connectorGateClass(connectorGateResultOf(t, "open", opened)); class != "outcome ok " {
		t.Fatal("open", class)
	}
	connectorGateRequireOK(t, "close behind open", connectorGateResultOf(t, "close behind open", closing))
	if connectorSlotUsable(s) || j.publications != 1 || starts.Load() != 1 || endpoint.closes != 1 || j.withdrawals != 0 {
		t.Fatalf("effects: publications=%d starts=%d closes=%d withdrawals=%d", j.publications, starts.Load(), endpoint.closes, j.withdrawals)
	}
	if operationClaimed(s.root, "cancelled-close") {
		t.Fatal("the cancelled waiter claimed its operation")
	}
}

// Production wiring: Shutdown cancels the lifetime before it waits for the
// admission an Open holds, and returns within its bound without retiring the
// slot. The late Open stays unknown; the final Shutdown withdraws it once and
// never reports it clean.
func TestComputerConnectorProductionShutdownIsBoundedWhileOpenHoldsTheAdmission(t *testing.T) {
	s, j, _, endpoint, in := newConnectorFixture(t)
	release, opened, starts := connectorHeldOpen(t, s, j, in)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	began := time.Now()
	done := connectorGateQueue(t, "shutdown behind open", func() <-chan connectorGateResult {
		result := make(chan connectorGateResult, 1)
		go func() { result <- connectorGateErr(s.Capability.Settle(ctx, s.Log.Close)) }()
		return result
	})
	if s.Lifetime.Err() == nil {
		t.Fatal("shutdown waited before cancelling the lifetime")
	}
	if class := connectorGateClass(connectorGateResultOf(t, "shutdown behind open", done)); class != "failure COMPUTER_AUTHORITY_STORE_UNAVAILABLE" {
		t.Fatal("bounded shutdown", class)
	}
	if elapsed := time.Since(began); elapsed > 5*time.Second {
		t.Fatal("shutdown outlived its bound", elapsed)
	}
	if endpoint.closes != 0 || j.withdrawals != 0 {
		t.Fatal("bounded shutdown retired the slot without the admission")
	}
	close(release)
	if r := connectorGateResultOf(t, "open", opened); r.err == nil {
		t.Fatal("an Open overtaken by shutdown reported success")
	}
	if err := s.Shutdown(); err == nil {
		t.Fatal("late unknown startup promoted to clean")
	}
	if j.publications != 1 || starts.Load() != 0 || endpoint.closes != 0 || j.withdrawals != 1 {
		t.Fatalf("effects: publications=%d starts=%d closes=%d withdrawals=%d", j.publications, starts.Load(), endpoint.closes, j.withdrawals)
	}
}

// Production wiring: Close and Shutdown join the renewal while holding only
// the connector admission. With the root publication IO lock the renewal poll
// takes held elsewhere, both still complete and settle exactly once.
func TestComputerConnectorProductionCloseJoinsRenewalWithoutRootPublicationLock(t *testing.T) {
	for _, path := range []string{"close", "shutdown"} {
		t.Run(path, func(t *testing.T) {
			timers := &stoppedPollTimers{}
			s, j, _, endpoint, in := newTimedConnectorFixture(t, timers)
			out := connectorOpen(t, s, "open", in)
			// The renewal is attached right before it starts; the session test
			// TestCloseJoinsTheRenewal pins the start and the join.
			if timers.polls.Load() != 1 {
				t.Fatal("open started no renewal")
			}
			s.root.effects.Lock()
			defer s.root.effects.Unlock()
			result := make(chan error, 1)
			go func() {
				if path == "close" {
					_, err := s.Close(context.Background(), "close", wire.ComputerConnectorClose{Binding: out.Endpoint.Binding})
					result <- err
					return
				}
				result <- s.Shutdown()
			}()
			select {
			case err := <-result:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal(path, "waited for the root publication lock")
			}
			withdrawals := 1
			if path == "close" {
				withdrawals = 0 // an ordinary Close releases the participant
			}
			if connectorSlotUsable(s) || j.publications != 1 || endpoint.closes != 1 || j.withdrawals != withdrawals {
				t.Fatalf("effects: publications=%d closes=%d withdrawals=%d", j.publications, endpoint.closes, j.withdrawals)
			}
		})
	}
}

// connectorOpenWaitsInRefresh reports whether a goroutine is blocked on a
// mutex inside the approval refresh an Open called.
func connectorOpenWaitsInRefresh() bool {
	buffer := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buffer, true)
		if n < len(buffer) {
			buffer = buffer[:n]
			break
		}
		buffer = make([]byte, 2*len(buffer))
	}
	for _, g := range strings.Split(string(buffer), "\n\n") {
		header, _, _ := strings.Cut(g, "\n")
		if (strings.Contains(header, "[sync.Mutex.Lock") || strings.Contains(header, "[semacquire")) &&
			strings.Contains(g, "publication.Session[...].RefreshApproval(") && strings.Contains(g, "session.(*Capability[...]).Open(") {
			return true
		}
	}
	return false
}

// Lock witness: Open does not hold the root publication lock (effects) when
// it refreshes approval, which takes and releases that lock itself; it takes
// it right after and holds it to return. While another holder has the lock,
// Open waits inside the refresh before any owner approval read or
// publication. Every effect after the refresh sees the lock held, and the
// lock is free once Open returns.
func TestComputerConnectorOpenHoldsRootPublicationLockFromRefreshToReturn(t *testing.T) {
	s, j, _, _, in := newConnectorFixture(t)
	base := "/private/tmp/lifecycle"
	in.LifecycleRoot = &base
	p := probeConnectorOpen(s, j)
	var approvals, publications atomic.Int32
	var witnessed []string
	witness := func(step string) {
		if s.root.effects.TryLock() {
			s.root.effects.Unlock()
			witnessed = append(witnessed, step+" free")
			return
		}
		witnessed = append(witnessed, step+" held")
	}
	p.onApproval = func() { approvals.Add(1); witness("approval") }
	j.afterAdmit = func() { publications.Add(1); witness("publish") }
	p.beforeStart = func() { witness("start") }
	p.afterLaunch = func() { witness("launch") }
	s.root.effects.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := s.Open(context.Background(), "open", in)
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for !connectorOpenWaitsInRefresh() {
		select {
		case err := <-done:
			s.root.effects.Unlock()
			t.Fatal("Open finished while another holder had the root publication lock", err)
		default:
		}
		if time.Now().After(deadline) {
			s.root.effects.Unlock()
			t.Fatal("Open never waited for the root publication lock inside its approval refresh")
		}
		runtime.Gosched()
	}
	if approvals.Load() != 0 || publications.Load() != 0 {
		s.root.effects.Unlock()
		t.Fatal("Open read approval or published before its refresh took the lock")
	}
	s.root.effects.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Open did not finish after the lock was released")
	}
	want := []string{"approval held", "approval held", "publish held", "start held", "launch held"}
	if !slices.Equal(witnessed, want) {
		t.Fatalf("lock witness %v, want %v", witnessed, want)
	}
	if !s.root.effects.TryLock() {
		t.Fatal("Open kept the root publication lock after it returned")
	}
	s.root.effects.Unlock()
}

// routeRefusals lists each method with its Concurrent flag and what it answers
// a request that is not JSON and an empty object without an operation.
func routeRefusals(set string, methods map[string]envelope.Method) []string {
	answer := func(method envelope.Method, body string) string {
		out, err := method.Handle(context.Background(), envelope.Request{Body: []byte(body)})
		if err != nil {
			return "error " + err.Error()
		}
		return strings.TrimSpace(out.Status + " " + out.Code)
	}
	var lines []string
	for name, method := range methods {
		lines = append(lines, fmt.Sprintf("%s %s %t | %s | %s", set, name, method.Concurrent, answer(method, "{"), answer(method, "{}")))
	}
	slices.Sort(lines)
	return lines
}

// Every route of the connector's host pipe, of its socket and of the root
// ingress keeps its refusal and its Concurrent flag.
func TestComputerConnectorRouteRefusalsKeepTheirCodes(t *testing.T) {
	s, _, _, endpoint, in := newConnectorFixture(t)
	deps, _, _ := chatMutationDependencies()
	var err error
	if s.root.mutations, err = settingsMutations(s.root, deps); err != nil {
		t.Fatal(err)
	}
	s.root.processes = shellDouble(func(context.Context, computercapabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
		return nil, nil, errors.New("fixture has no shell producer")
	})
	got := routeRefusals("host", s.Methods())
	got = append(got, routeRefusals("ingress", s.root.Methods())...)
	connectorOpen(t, s, "open", in)
	t.Cleanup(func() { _ = s.Shutdown() })
	got = append(got, routeRefusals("socket", endpoint.methods)...)
	if strings.Join(got, "\n") != strings.TrimSpace(connectorRouteRefusals) {
		t.Fatalf("route refusals changed:\n%s", strings.Join(got, "\n"))
	}
}

const connectorRouteRefusals = `
host computer.connector.health false | refused invalid_ingress_request | refused invalid_ingress_request
host computer.connector.polling false | refused invalid_ingress_request | refused invalid_ingress_request
host computer.connector.verification false | refused invalid_ingress_request | refused invalid_ingress_request
ingress computer.settings.list true | refused invalid_ingress_request | refused invalid_ingress_request
ingress computer.workspace.bootstrap false | refused invalid_bootstrap_request | refused invalid_bootstrap_request
ingress computer.workspace.catalogue false | refused invalid_catalogue_request | refused invalid_catalogue_request
ingress computer.workspace.list false | refused invalid_list_request | refused invalid_list_request
ingress computer.workspace.read false | refused invalid_read_request | refused invalid_read_request
ingress computer.workspace.search false | refused invalid_search_request | refused invalid_search_request
socket computer.connector.verification false | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.process.cancel true | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.process.input true | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.process.list true | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.process.read true | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.process.start true | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.workspace.bootstrap false | refused invalid_bootstrap_request | refused invalid_bootstrap_request
socket computer.workspace.catalogue false | refused invalid_catalogue_request | refused invalid_catalogue_request
socket computer.workspace.edit true | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.workspace.list false | refused invalid_list_request | refused invalid_list_request
socket computer.workspace.mutation.read true | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.workspace.read false | refused invalid_read_request | refused invalid_read_request
socket computer.workspace.remove true | refused invalid_ingress_request | refused invalid_ingress_request
socket computer.workspace.search false | refused invalid_search_request | refused invalid_search_request
socket computer.workspace.write true | refused invalid_ingress_request | refused invalid_ingress_request
`

func TestConnectorVerificationWithoutFoldersUnderFullCommands(t *testing.T) {
	for _, shell := range []bool{false, true} {
		t.Run(fmt.Sprintf("shell=%t", shell), func(t *testing.T) {
			s, access, _, endpoint, input := newConnectorFixture(t)
			t.Cleanup(func() { _ = s.Shutdown() })
			a := &access.approval
			a.Workspaces, a.ExcludedPaths = nil, nil
			a.Commands, a.Network, a.Capabilities = authority.FullCommands, authority.ApprovedNetwork, []authority.Capability{authority.Shell}
			access.PutApproval(*a)
			input.Publication = s.root.approve(*a)
			deps, _, _ := chatMutationDependencies()
			var err error
			if s.root.mutations, err = settingsMutations(s.root, deps); err != nil {
				t.Fatal(err)
			}
			if shell {
				s.root.processes = shellDouble(func(context.Context, computercapabilityport.Execution, connectorShellRequest) (clientport.Prepared, clientport.ObservationWorkspace, error) {
					t.Fatal("discovery requested a shell")
					return nil, nil, errors.New("unexpected shell")
				})
			}
			access.onPublish = func(launch computercapabilityport.ConnectorLaunch) {
				// Full commands need no restricted shell.
				if !launch.Admission.Policy.WithoutFolders() || launch.Admission.Policy.NoAccess() {
					t.Fatal("wrong participant policy")
				}
			}
			opened := connectorOpen(t, s, "open", input)
			e := opened.Execution
			out := computerInvoke(t, endpoint.methods["computer.workspace.catalogue"],
				wire.ComputerCatalogueRequest{
					OwnerId:       e.OwnerId,
					SessionId:     e.SessionId,
					TaskId:        e.TaskId,
					TaskEpoch:     e.TaskEpoch,
					ParticipantId: e.ParticipantId,
					TurnId:        e.TurnId,
					Generation:    e.Generation,
					CallId:        "catalogue",
				})
			if out.Status != "ok" {
				t.Fatal(out.Status, out.Code)
			}
			binding := opened.Endpoint.Binding
			result, err := verificationInvoke(t, endpoint.methods["computer.connector.verification"], wire.ComputerConnectorVerificationQuery{Binding: binding})
			if verificationState(t, result, err).Binding != binding {
				t.Fatal("wrong connection")
			}
		})
	}
}
