package container

// Real admitted connector, TaskProfile/original Codex reader, registered desktop
// transport and canonical DTOs. Persistence, clock, endpoint and provider proxy
// are controlled in-memory boundaries. No native/account/provider qualification.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/bind"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/taskfixture"
)

// selectedCodexReadMethod is the wire name of the one selected read.
const selectedCodexReadMethod = "task.codex.selected.read"

type readConnectorJournal struct{ *taskPublicationStore }

func (j readConnectorJournal) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := j.approval.Clone()
	return inspect(accessrepo.Status{Revision: j.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
}

func (j readConnectorJournal) PublishConnector(ctx context.Context, in computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	p, err := j.Admit(ctx, j.revision, in.Admission, in.Participant)
	if err != nil {
		return computerrepo.ConnectorPublication{}, err
	}
	return computerrepo.ConnectorPublication{Revision: j.revision, OriginalPublished: true, Participant: p.Clone(), Approval: j.approval.Clone()}, nil
}
func (readConnectorJournal) ResumeConnector(context.Context, computerrepo.ConnectorLaunch) (computerrepo.ConnectorPublication, error) {
	return computerrepo.ConnectorPublication{}, errors.New("unexpected resume")
}
func (readConnectorJournal) WithdrawConnectorForStop(context.Context, string, string) error {
	return errors.New("unexpected original stop")
}
func (j readConnectorJournal) WithdrawConnector(_ context.Context, id string) error {
	j.RevokeParticipant(id)
	return nil
}

func selectedReadConnectorFixture(t *testing.T, selected bool, afterRead ...func(*computerConnector, *taskReadSourceFixture, *thread.Response) error) (*computerConnector, *taskReadSourceFixture, *connectorEndpointFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	return selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
		if !selected {
			return
		}
		reader := f.selectReader(t)
		if len(afterRead) != 0 {
			original := reader
			reader = thread.ReaderFunc(func(ctx context.Context, in thread.Request) (*thread.Response, error) {
				out, err := original.Read(ctx, in)
				if err == nil {
					err = afterRead[0](s, f, out)
				}
				return out, err
			})
		}
		s.root.codexRead = selectedRead("codex", reader)
	})
}

// selectedReadConnectorWith opens one admitted connector after configure has set
// its optional read source.
func selectedReadConnectorWith(t *testing.T, configure func(*computerConnector, *taskReadSourceFixture)) (*computerConnector, *taskReadSourceFixture, *connectorEndpointFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	f := newTaskReadSourceFixture(t)
	p := f.publication
	p.ingress.store = readConnectorJournal{p.store}
	f.input.HostID, p.f.task.Pipe.Selection.Binding.HostID = "codex", "codex"
	endpoint := &connectorEndpointFixture{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := composeConnector(ctx, p.ingress, readConnectorJournal{p.store}, p.store.clock, func(_ context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: binding, SocketPath: "/fixture/connector.sock", Token: strings.Repeat("a", 64)}
		endpoint.methods = methods
		return endpoint, nil
	}, nil, readConnectorJournal{p.store})
	if err != nil {
		t.Fatal(err)
	}
	configure(s, f)
	in := wire.ComputerConnectorOpen{Publication: p.ingress.receipt(), RuntimeId: "runtime", ConnectorGeneration: "1", LaunchDigest: strings.Repeat("b", 64)}
	opened, err := s.Open(ctx, "connector-open", in)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Shutdown(); err != nil {
			t.Error(err)
		}
	})
	return s, f, endpoint, opened
}

func selectedReadTransport(t *testing.T, endpoint *connectorEndpointFixture) func(string, json.RawMessage) wire.Outcome {
	t.Helper()
	server, err := desktopserver.New(desktopserver.Config{BuildID: BuildID, ProfileID: endpoint.value.Binding.ProfileId, Generation: endpoint.value.Binding.BackendGeneration, Methods: endpoint.methods})
	if err != nil {
		t.Fatal(err)
	}
	host, backend := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, backend, backend) }()
	t.Cleanup(func() { cancel(); _ = host.Close(); <-done })
	sequence := 0
	call := func(method string, body json.RawMessage) wire.Outcome {
		sequence++
		in := wire.Request{Jsonrpc: "2.0", Id: taskfixture.WireTestID(sequence), Method: method}
		in.Params.Body = body
		if method != "core.handshake" {
			in.Params.Context = &wire.Context{ProfileId: endpoint.value.Binding.ProfileId, BackendGeneration: endpoint.value.Binding.BackendGeneration}
		}
		data, err := json.Marshal(in)
		if err != nil || ipc.WriteFrame(host, data) != nil {
			t.Fatal("transport request failed", err)
		}
		raw, err := ipc.ReadFrame(host)
		var response wire.Response
		if err != nil || json.Unmarshal(raw, &response) != nil || response.Result == nil {
			t.Fatal("transport response failed", string(raw), err)
		}
		return *response.Result
	}
	hello, _ := json.Marshal(wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: BuildID, ProfileId: endpoint.value.Binding.ProfileId})
	identity := call("core.handshake", hello)
	var value wire.Identity
	if identity.Status != "ok" || json.Unmarshal(identity.Data, &value) != nil || slices.Contains(value.Capabilities, selectedCodexReadMethod) != (endpoint.methods[selectedCodexReadMethod].Handle != nil) {
		t.Fatal("crossed read capability")
	}
	return call
}

// The handoff is off unless the launch turned it on, and never reaches the host
// pipe. Sight alone registers only reads; control adds the changes. Registering
// opens nothing.
func TestTaskHandoffIsRegisteredOnlyWhereTheLaunchTurnedItOn(t *testing.T) {
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.operation", "task.handoff.result", "task.handoff.status"}
	for name, c := range map[string]struct {
		rights tasklaunch.HandoffRights
		want   []string
	}{
		"off":           {},
		"create alone":  {rights: tasklaunch.HandoffRights{Create: true}},
		"start":         {tasklaunch.HandoffRights{See: true, Create: true}, slices.Sorted(slices.Values(append([]string{"task.handoff.create"}, reads...)))},
		"control alone": {rights: tasklaunch.HandoffRights{Control: true}},
		"see":           {tasklaunch.HandoffRights{See: true}, reads},
		"control":       {tasklaunch.HandoffRights{See: true, Control: true}, slices.Sorted(slices.Values(append([]string{"task.handoff.create", "task.handoff.message", "task.handoff.continue", "task.handoff.stop"}, reads...)))},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, endpoint, opened := selectedReadConnectorWith(t, func(s *computerConnector, _ *taskReadSourceFixture) {
				tasks := &taskArea{lifetime: context.Background(), owned: &container{computers: computerOwners{ingress: s.root}},
					read: tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir(), Handoff: c.rights}}
				s.root.handoff = tasks.handoff(nil)
			})
			handoff := func(methods map[string]envelope.Method) (named []string) {
				for _, method := range slices.Sorted(maps.Keys(methods)) {
					if strings.HasPrefix(method, "task.handoff.") {
						named = append(named, method)
					}
				}
				return named
			}
			if got := handoff(endpoint.methods); !slices.Equal(got, c.want) || opened.CodexRead != nil {
				t.Fatal("connector", got)
			}
			if got := append(handoff(s.Methods()), handoff(s.root.Methods())...); len(got) != 0 {
				t.Fatal("host pipe", got)
			}
			if len(c.want) == 0 {
				out := selectedReadTransport(t, endpoint)("task.handoff.list", json.RawMessage(`{}`))
				if out.Status != "unavailable" || out.Code == nil || *out.Code != "capability_unavailable" {
					t.Fatal("a call without the switch", out)
				}
			}
		})
	}
}

// The owner lists and stops on the host pipe whatever the launch granted the
// connector, the connector has neither method, and the end of the run ends what
// only the owner opened.
func TestTaskOwnerMethodsNeedNoRightOfTheConnector(t *testing.T) {
	for name, rights := range map[string]tasklaunch.HandoffRights{"off": {}, "see": {See: true}, "control": {See: true, Control: true}} {
		t.Run(name, func(t *testing.T) {
			h := composeHandoff(t, func(h *handoffRun) { h.rights = &rights })
			methods, err := invocation.Open(bind.HandoffOwner(h.run.task().handoff.Owner()))
			if err != nil {
				t.Fatal(err)
			}
			if names := slices.Sorted(maps.Keys(methods)); !slices.Equal(names, []string{"task.owner.list", "task.owner.release", "task.owner.stop"}) {
				t.Fatal("host pipe", names)
			}
			for method := range h.endpoint.methods {
				if strings.HasPrefix(method, "task.owner.") {
					t.Fatal("the connector serves", method)
				}
			}
			call := func(method, operation string, body any) *envelope.Outcome {
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				out, err := methods[method].Handle(context.Background(), envelope.Request{OperationID: operation, Body: raw})
				if err != nil {
					t.Fatal(err)
				}
				return out
			}
			if out := call("task.owner.list", "", struct{}{}); out.Status != "ok" || string(out.Data) != `{"rows":[]}` || h.openings.Load() != 1 {
				t.Fatal("list", out.Status, out.Code, h.openings.Load())
			}
			press := wire.TaskHandoffStop{TaskId: "t-000000000000000000000000", DispatchId: "dispatch", DeadlineMillis: fmt.Sprint(time.Now().Add(15 * time.Second).UnixMilli())}
			if out := call("task.owner.stop", "press", press); out.Status != "refused" || out.Code != task.ErrNotFound.Error() {
				t.Fatal("stop", out.Status, out.Code)
			}
			if err := ended(t, h.closing()); err != nil || !slices.Contains(h.events.all(), "lifetime ended") {
				t.Fatal("the end of the run", err, h.events.all())
			}
			if out := call("task.owner.list", "", struct{}{}); out.Status != "unavailable" {
				t.Fatal("answered after the end", out.Status)
			}
		})
	}
}

// runEvents is the order in which the end of a run did things.
type runEvents struct {
	mu   sync.Mutex
	seen []string
}

func (e *runEvents) add(event string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.seen = append(e.seen, event)
}

func (e *runEvents) all() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return slices.Clone(e.seen)
}

// handoffScratch is the one scratch of the run, under the identity the scripted
// provider accepts.
type handoffScratch struct {
	path   string
	events *runEvents
	opens  atomic.Int32
	mu     sync.Mutex
	closed []storeport.SelectedJoins
}

func (s *handoffScratch) Open(context.Context) (storeport.SelectedScratch, error) {
	s.opens.Add(1)
	return storeport.SelectedScratch{Path: s.path, Device: 7, Inode: 4}, nil
}

func (s *handoffScratch) Close(_ context.Context, joins storeport.SelectedJoins) error {
	s.events.add("scratch released")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = append(s.closed, joins)
	return nil
}

func (s *handoffScratch) releases() []storeport.SelectedJoins {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.closed)
}

// heldListJournal holds a list of the journal until it is let go.
type heldListJournal struct {
	repo.AdmissionJournal
	events           *runEvents
	entered, release chan struct{}
}

func (j *heldListJournal) List(context.Context) ([]repo.ProfileTask, error) {
	if j.entered != nil {
		close(j.entered)
		<-j.release
		j.events.add("call released")
	}
	return nil, nil
}

type handoffRun struct {
	run       *container
	source    *taskReadSourceFixture
	endpoint  *connectorEndpointFixture
	call      func(string, json.RawMessage) wire.Outcome
	events    *runEvents
	journal   *heldListJournal
	directory *handoffScratch
	openings  atomic.Int32
	// ending runs inside the end of the lifetime.
	ending func()
	// opening, when set, answers instead of the one profile.
	opening error
	// rights are the launch's; nil is both.
	launch           *tasklaunch.Read
	rights           *tasklaunch.HandoffRights
	commandsOff      bool
	withoutMutations bool
}

// composeHandoff composes the read and the handoff through the task area, over
// the slot of one connector.
func composeHandoff(t *testing.T, prepare func(*handoffRun)) *handoffRun {
	t.Helper()
	h := &handoffRun{events: &runEvents{}}
	_, f, endpoint, _ := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
		p := f.publication
		s.root.processes = func(context.Context, computercapability.Execution, processdomain.ShellInput) (computerclient.Prepared, computerclient.ObservationWorkspace, error) {
			t.Fatal("a read ran a command")
			return nil, nil, task.ErrUnavailable
		}
		profile := f.publication.f.profile
		h.source = f
		h.journal = &heldListJournal{AdmissionJournal: profile.journal.Journal, events: h.events}
		profile.journal.Journal = h.journal
		closeJournal := profile.journal.Retire
		profile.journal.Retire = func() error {
			h.events.add("lifetime ended")
			if h.ending != nil {
				h.ending()
			}
			return closeJournal()
		}
		h.directory = &handoffScratch{path: f.input.ScratchRoot, events: h.events}
		h.run = &container{lifetime: desktoplifetime.NewLifetime(context.Background()), chats: chatOwners{conversations: profile.chat}, computers: computerOwners{ingress: s.root, connector: &Connector{}}}
		area := &taskArea{lifetime: context.Background(), owned: h.run}
		area.codex.Get(func() taskCodex {
			return taskCodex{codexclient.ProfileRead{HostID: "codex", Verifier: func() codexclient.SelectionVerifier { return f.verifier }, Now: f.input.Now},
				&codexclient.Native{Verifier: func() codexclient.SelectionVerifier { return f.verifier }, Clients: f.publication.f.clients}}
		})
		area.shared.Get(func() *profilesvc.Shared[*TaskProfile] {
			return profilesvc.NewShared(h.directory, func() (*TaskProfile, error) {
				h.openings.Add(1)
				if h.opening != nil {
					return nil, h.opening
				}
				return profile, nil
			}, context.WithTimeout)
		})
		if prepare != nil {
			prepare(h)
		}
		if !h.withoutMutations {
			deps, _, _ := chatMutationDependencies()
			var err error
			s.root.mutations, err = SettingsMutations(s.root.held, s.root.root, s.root.operations, deps)
			if err != nil {
				t.Fatal(err)
			}
		}
		readRef := &sourcect.ReadReference{ThreadID: "thread-exact", TurnID: "turn-1"}
		if h.commandsOff {
			p.approval.Commands = authority.NoCommands
			p.approval.Generation++
			p.approval.Workspaces[0].GitHistoryApproved = false
			p.metadata.ComputerGeneration = "8"
			p.metadata.VerifiedWorkspaceID, p.metadata.VerifiedComputerGeneration = "", "0"
			readRef = nil
		} else {
			p.approval.Capabilities = append(p.approval.Capabilities, authority.Shell)
			p.approval.Workspaces[0].ShellVerified = true
		}
		if err := publishTaskReadMetadata(t, p, &p.metadata, readRef); err != nil {
			t.Fatal(err)
		}
		rights := tasklaunch.HandoffRights{See: true, Control: true}
		if h.rights != nil {
			rights = *h.rights
		}
		read := tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir(), Handoff: rights}
		if h.launch != nil {
			read = *h.launch
		}
		area.compose(h.run, read)
	})
	h.source, h.endpoint = f, endpoint
	h.call = selectedReadTransport(t, endpoint)
	t.Cleanup(func() { _ = h.run.closeCodexRead() })
	return h
}

func (h *handoffRun) read() wire.Outcome {
	return h.call(selectedCodexReadMethod, json.RawMessage(`{}`))
}

func (h *handoffRun) list() wire.Outcome {
	return h.call("task.handoff.list", json.RawMessage(`{}`))
}

// closing ends the read and the handoff as a retirement does.
func (h *handoffRun) closing() <-chan error {
	done := make(chan error, 1)
	go func() { done <- h.run.closeCodexRead() }()
	return done
}

func reached(t *testing.T, what string, ch <-chan struct{}) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("never reached: " + what)
	}
}

func ended(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the run did not end its read and handoff")
		return nil
	}
}

func TestTaskHandoffCreateNeedsTheWriteCapabilityOfTheSlot(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) { h.withoutMutations = true })
	body, err := json.Marshal(wire.TaskHandoffCreate{ProjectId: "saved-project", ExpectedRevision: "0000000000000000000000000000000000000000",
		Message: "goal", DeadlineMillis: fmt.Sprint(time.Now().Add(15 * time.Second).UnixMilli())})
	if err != nil {
		t.Fatal(err)
	}
	out, err := h.endpoint.methods["task.handoff.create"].Handle(context.Background(), envelope.Request{OperationID: "operation-1", Body: body})
	if err != nil || out.Status != "unavailable" || out.Code != task.ErrUnavailable.Error() || h.openings.Load() != 0 {
		t.Fatal("a create went past a slot that may not write", out, err, h.openings.Load())
	}
	if listed := h.list(); listed.Status != "ok" || h.openings.Load() != 1 {
		t.Fatal("the slot did not answer a read", listed)
	}
}

func TestOrdinaryHandoffOffersReadsAndCreate(t *testing.T) {
	read, err := tasklaunch.Decode(tasklaunch.Flag{Value: "codex", Count: 1}, tasklaunch.Flag{Value: t.TempDir(), Count: 1}, true)
	if err != nil {
		t.Fatal(err)
	}
	h := composeHandoff(t, func(h *handoffRun) { h.launch = read })
	if _, ok := h.endpoint.methods[selectedCodexReadMethod]; ok {
		t.Fatal("exposed unrelated provider history")
	}
	for _, action := range []string{"catalogue", "list", "status", "operation", "result", "create"} {
		if _, ok := h.endpoint.methods["task.handoff."+action]; !ok {
			t.Fatal(action)
		}
	}
	for _, action := range []string{"message", "continue", "stop", "release"} {
		if _, ok := h.endpoint.methods["task.handoff."+action]; ok {
			t.Fatal(action)
		}
	}
	if out := h.call("task.handoff.catalogue", json.RawMessage(`{}`)); out.Status != "ok" || !strings.Contains(string(out.Data), "saved-project") {
		t.Fatal(out)
	}
	if out := h.list(); out.Status != "ok" || h.openings.Load() != 1 {
		t.Fatal(out, h.openings.Load())
	}
}

// taskProfileUnclosedBoundary launches a client whose end is not known.
type taskProfileUnclosedBoundary struct{ codexclient.Boundary }

type taskProfileUnclosedProcess struct{ codexclient.Process }

func (p taskProfileUnclosedProcess) Close() error {
	_ = p.Process.Close()
	return task.ErrUnknown // Controlled missing termination proof.
}

func (b taskProfileUnclosedBoundary) Launch(ctx context.Context, s codexclient.Selection) (codexclient.Process, error) {
	process, err := b.Boundary.Launch(ctx, s)
	if err != nil {
		return nil, err
	}
	return taskProfileUnclosedProcess{process}, nil
}

// The read and the handoff use one lifetime and one scratch. Ending the run ends
// the lifetime under a read that is still in flight, joins it, and only then
// releases the scratch, once.
func TestTaskHandoffAndSelectedReadEndTogether(t *testing.T) {
	for name, clientFails := range map[string]bool{"clean": false, "a client that does not close": true} {
		t.Run(name, func(t *testing.T) {
			h := composeHandoff(t, func(h *handoffRun) {
				if !clientFails {
					return
				}
				pipe := h.source.publication.f.task.Pipe
				h.source.publication.f.clients.New = func(selected codexclient.ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*codexclient.Client, error) {
					x := selected.Selection
					return codexclient.New(codexclient.Options{Selection: x, Followup: selected.Followup, Interrupt: selected.Interrupt, Boundary: taskProfileUnclosedBoundary{pipe},
						Now: func() time.Time { return x.GrantedAt.Add(time.Minute) }, Recheck: grant, RecheckDispatch: dispatch})
				}
			})
			if read, listed := h.read(), h.list(); read.Status != "ok" || listed.Status != "ok" {
				t.Fatal("the read and the handoff did not both open", read, listed)
			}
			if h.openings.Load() != 1 || h.directory.opens.Load() != 1 {
				t.Fatal("the journal or the scratch was opened twice", h.openings.Load(), h.directory.opens.Load())
			}
			h.journal.entered, h.journal.release = make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(h.journal.release) }) }
			defer release()
			lifetime := make(chan struct{})
			h.ending = func() { close(lifetime) }
			inFlight := make(chan wire.Outcome, 1)
			go func() { inFlight <- h.list() }()
			reached(t, "the call in flight", h.journal.entered)
			done := h.closing()
			reached(t, "the end of the lifetime, with a read in flight", lifetime)
			select {
			case err := <-done:
				t.Fatal("ended without the call in flight", err)
			case <-time.After(100 * time.Millisecond):
			}
			release()
			err := ended(t, done)
			<-inFlight
			if clientFails != errors.Is(err, task.ErrUnknown) || !clientFails && err != nil {
				t.Fatal("the end of the client was not told", err)
			}
			if got := h.events.all(); !slices.Equal(got, []string{"lifetime ended", "call released", "scratch released"}) {
				t.Fatal("out of order", got)
			}
			joins := storeport.SelectedJoins{OriginalClientExit: !clientFails, ReadHandlersDrained: true}
			if got := h.directory.releases(); !slices.Equal(got, []storeport.SelectedJoins{joins}) {
				t.Fatal("scratch", got)
			}
			if listed, read := h.list(), h.read(); listed.Status == "ok" || read.Status == "ok" || h.openings.Load() != 1 {
				t.Fatal("answered after the end", listed, read)
			}
		})
	}
}

// A first selected read that arrives while the run ends the shared lifetime is
// refused without a trace.
func TestTaskSelectedReadDuringTheEndOfTheHandoffLeavesNothing(t *testing.T) {
	h := composeHandoff(t, nil)
	if listed := h.list(); listed.Status != "ok" {
		t.Fatal(listed)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	h.ending = func() { close(entered); <-release }
	done := h.closing()
	reached(t, "the end of the lifetime", entered)
	read := h.read()
	close(release)
	if err := ended(t, done); err != nil {
		t.Fatal("a late first read spoiled the end of the run", err)
	}
	if read.Status == "ok" || h.source.factories.Load() != 0 {
		t.Fatal("a read opened over an ending lifetime", read)
	}
}

// A run that closes serves nothing any more by the time it waits for the read.
func TestAClosingRunWithdrawsBeforeItEndsTheRead(t *testing.T) {
	h := composeHandoff(t, nil)
	if read, listed := h.read(), h.list(); read.Status != "ok" || listed.Status != "ok" {
		t.Fatal(read, listed)
	}
	// What every read and every task call is granted from. The fence's active bit is
	// no part of it: only a bound conversation sets that, and none is bound here.
	serving := func() bool {
		_, err := h.run.computer().ingress.currentCodexAuthority(context.Background(), "codex", h.source.input.ScratchRoot)
		return err == nil
	}
	if !serving() {
		t.Fatal("nothing was served before the end")
	}
	served := true
	h.ending = func() { served = serving() }
	done := make(chan error, 1)
	go func() { done <- h.run.withdrawAndCloseRead() }()
	if err := ended(t, done); err != nil || served {
		t.Fatal("the lifetime ended under a live publication", err, served)
	}
}

// What the handoff alone knows about its end reaches the caller of the run.
func TestTaskHandoffUnknownOpeningReachesTheEndOfTheRun(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) {
		h.opening = profilesvc.Refuse("TASK_RUNTIME_OUTCOME_UNKNOWN")
	})
	if listed := h.list(); listed.Status != "unknown" || listed.Code == nil || *listed.Code != task.ErrUnknown.Error() {
		t.Fatal("an unknown opening was told as a plain refusal", listed)
	}
	if err := ended(t, h.closing()); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("the unknown opening was lost", err)
	}
}

func TestOrdinaryHandoffWithoutCommandsShowsOnlySavedWork(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) { h.commandsOff = true })
	if out := h.list(); out.Status != "ok" {
		t.Fatal(out)
	}
	out := h.call("task.handoff.catalogue", json.RawMessage(`{}`))
	var catalogue wire.TaskHandoffCatalogue
	if out.Status != "ok" || json.Unmarshal(out.Data, &catalogue) != nil || len(catalogue.Projects) != 1 {
		t.Fatal(out)
	}
	project := catalogue.Projects[0]
	if project.ProjectId != "saved-project" || !project.See || project.Control || project.Capabilities != (wire.TaskCapabilities{}) {
		t.Fatal(project)
	}
}

func TestWithdrawalWhileTheJournalIsOpenWithholdsThePage(t *testing.T) {
	h := composeHandoff(t, func(h *handoffRun) { h.rights = &tasklaunch.HandoffRights{See: true} })
	h.journal.entered, h.journal.release = make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(h.journal.release) }) }
	defer release()
	done := make(chan wire.Outcome, 1)
	go func() { done <- h.list() }()
	reached(t, "journal list", h.journal.entered)
	p := h.source.publication
	revoked := p.approval.Clone()
	revoked.Generation++
	revoked.Commands = authority.NoCommands
	p.store.PutApproval(revoked)
	release()
	select {
	case out := <-done:
		if out.Status == "ok" {
			t.Fatal("disclosed after withdrawal", out)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("project withdrawal blocked the read")
	}
}
