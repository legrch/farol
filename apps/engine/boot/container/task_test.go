package container

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	lifetimecap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/lifetime"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/inbound/cli/launch"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/taskfixture"
)

type NativeCodexReadSelection = tasklaunch.Read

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

// handoffConnectorWith opens one admitted connector after configure has set what
// it serves.
func handoffConnectorWith(t *testing.T, configure func(*computerConnector, *taskReadSourceFixture)) (*computerConnector, *taskReadSourceFixture, *connectorEndpointFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	f := newTaskReadSourceFixture(t)
	p := f.publication
	p.ingress.store = readConnectorJournal{p.store}
	p.f.task.Pipe.Selection.Binding.HostID = "codex"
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

func handoffTransport(t *testing.T, endpoint *connectorEndpointFixture) func(string, json.RawMessage) wire.Outcome {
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
	if identity.Status != "ok" || json.Unmarshal(identity.Data, &value) != nil || slices.Contains(value.Capabilities, "task.handoff.list") != (endpoint.methods["task.handoff.list"].Handle != nil) {
		t.Fatal("crossed capability")
	}
	return call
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
	closed []storeport.ScratchJoins
}

func (s *handoffScratch) Open(context.Context) (storeport.Scratch, error) {
	s.opens.Add(1)
	return storeport.Scratch{Path: s.path, Device: 7, Inode: 4}, nil
}

func (s *handoffScratch) Close(_ context.Context, joins storeport.ScratchJoins) error {
	s.events.add("scratch released")
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = append(s.closed, joins)
	return nil
}

func (s *handoffScratch) releases() []storeport.ScratchJoins {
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
	// opening, when set, answers instead of the one profile.
	opening error
}

// composeHandoff composes the handoff through the task area, over the slot of
// one connector.
func composeHandoff(t *testing.T, prepare func(*handoffRun)) *handoffRun {
	t.Helper()
	h := &handoffRun{events: &runEvents{}}
	_, f, endpoint, _ := handoffConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
		p := f.publication
		s.root.processes = func(context.Context, computercapability.Execution, processdomain.ShellInput) (computerclient.Prepared, computerclient.ObservationWorkspace, error) {
			t.Fatal("a read ran a command")
			return nil, nil, task.ErrUnavailable
		}
		profile, kept := f.publication.f.profile, f.publication.f.journal
		h.source = f
		h.journal = &heldListJournal{AdmissionJournal: kept.Journal, events: h.events}
		kept.Journal = h.journal
		closeJournal := kept.Retire
		kept.Retire = func() error {
			h.events.add("lifetime ended")
			return closeJournal()
		}
		h.directory = &handoffScratch{path: f.scratchRoot, events: h.events}
		h.run = &container{lifetime: desktoplifetime.NewLifetime(context.Background()), chats: chatOwners{conversations: f.publication.f.chat.ingress}, computers: computerOwners{ingress: s.root, connector: &Connector{}}}
		area := &taskArea{lifetime: context.Background(), owned: h.run}
		area.codex.Get(func() taskCodex {
			verifier := func() codexclient.SelectionVerifier { return f.verifier }
			// The clock stands inside the grant of the publication.
			granted := f.publication.f.task.Pipe.Selection.GrantedAt
			return taskCodex{verifier, &codexclient.Native{Verifier: verifier, Clients: f.publication.f.clients}, func() time.Time { return granted.Add(time.Minute) }}
		})
		area.shared.Get(func() capability.Lifetime {
			return lifetimecap.New(h.directory, func() (capability.Profile, error) {
				h.openings.Add(1)
				if h.opening != nil {
					return nil, h.opening
				}
				return profile, nil
			}, context.WithTimeout, time.Now)
		})
		if prepare != nil {
			prepare(h)
		}
		deps, _, _ := chatMutationDependencies()
		var err error
		s.root.mutations, err = SettingsMutations(s.root.held, s.root.root, s.root.operations, deps)
		if err != nil {
			t.Fatal(err)
		}
		p.approval.Capabilities = append(p.approval.Capabilities, authority.Shell)
		p.approval.Workspaces[0].ShellVerified = true
		if err := publishTaskReadMetadata(t, p, &p.metadata); err != nil {
			t.Fatal(err)
		}
		area.rights = task.HandoffRights{See: true, Control: true}
		area.compose(h.run, tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir()})
	})
	h.source, h.endpoint = f, endpoint
	h.call = handoffTransport(t, endpoint)
	t.Cleanup(func() { _ = h.run.ending().Handoff() })
	return h
}

func (h *handoffRun) list() wire.Outcome {
	return h.call("task.handoff.list", json.RawMessage(`{}`))
}

// unendedHandoff is a handoff whose lifetime may or may not have opened, so its
// end is never known.
func unendedHandoff(t *testing.T) *handoffRun {
	t.Helper()
	h := composeHandoff(t, func(h *handoffRun) { h.opening = task.Refuse("TASK_RUNTIME_OUTCOME_UNKNOWN") })
	if listed := h.list(); listed.Status != "unknown" {
		t.Fatal("an unknown opening was told as known", listed)
	}
	return h
}
