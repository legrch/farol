package task_test

// Real admitted connector, TaskProfile/original Codex reader, registered desktop
// transport and canonical DTOs. Persistence, clock, endpoint and provider proxy
// are controlled in-memory boundaries. No native/account/provider qualification.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot/container"
	computercapability "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	connectordomain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	connectorinfra "github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	handoffsvc "github.com/legrch/farol/apps/engine/modules/task/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/mapping"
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
		s.codexRead = selectedRead("codex", reader)
	})
}

// selectedReadConnectorWith opens one admitted connector after configure has set
// its optional read source.
func selectedReadConnectorWith(t *testing.T, configure func(*computerConnector, *taskReadSourceFixture)) (*computerConnector, *taskReadSourceFixture, *connectorEndpointFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	f := newTaskReadSourceFixture(t)
	p := f.publication
	f.input.HostID, p.f.task.Pipe.Selection.Binding.HostID = "codex", "codex"
	endpoint := &connectorEndpointFixture{}
	ctx := context.Background()
	s := readConnector(t, f, endpoint)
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
	server, err := desktopserver.New(desktopserver.Config{BuildID: readBuildID, ProfileID: endpoint.value.Binding.ProfileId, Generation: endpoint.value.Binding.BackendGeneration, Methods: endpoint.methods})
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
	hello, _ := json.Marshal(wire.Handshake{ProtocolMajor: wire.ProtocolMajor, ProtocolMinor: wire.ProtocolMinor, BuildId: readBuildID, ProfileId: endpoint.value.Binding.ProfileId})
	identity := call("core.handshake", hello)
	var value wire.Identity
	if identity.Status != "ok" || json.Unmarshal(identity.Data, &value) != nil || slices.Contains(value.Capabilities, selectedCodexReadMethod) != (endpoint.methods[selectedCodexReadMethod].Handle != nil) {
		t.Fatal("crossed read capability")
	}
	return call
}

func TestSelectedCodexReadWireOriginalReaderAndCapability(t *testing.T) {
	for _, selected := range []bool{false, true} {
		t.Run(map[bool]string{false: "old-backend", true: "selected"}[selected], func(t *testing.T) {
			_, f, endpoint, opened := selectedReadConnectorFixture(t, selected)
			call := selectedReadTransport(t, endpoint)
			if !selected {
				if opened.CodexRead != nil || endpoint.methods[selectedCodexReadMethod].Handle != nil || f.factories.Load() != 0 {
					t.Fatal("normal connector exposed read")
				}
				return
			}
			if opened.CodexRead == nil || f.publication.f.task.Pipe.Launches.Load() != 0 {
				t.Fatal("missing inert selection")
			}
			for _, include := range []bool{false, true} {
				body, _ := json.Marshal(wire.TaskSelectedCodexReadRequest{IncludeResult: &include})
				out := call(selectedCodexReadMethod, body)
				var data wire.TaskSelectedCodexReadResponse
				if out.Status != "ok" || wire.Validate("TaskSelectedCodexReadResponse", out.Data) != nil || json.Unmarshal(out.Data, &data) != nil || data.Selection != *opened.CodexRead || data.Retained || data.ResultEvidence != "provider_history" {
					t.Fatal("read failed", out, string(out.Data))
				}
				if include != (data.Text == "retained turn-1") {
					t.Fatal("result opt-in crossed", data)
				}
			}
			p := f.publication
			if f.factories.Load() != 1 || p.f.task.Pipe.Launches.Load() != 1 || p.f.profile.retained().Tasks != 0 || len(p.f.task.Store.Ops) != 0 || p.f.task.Pipe.Count("thread/start") != 0 || p.f.task.Pipe.Count("turn/start") != 0 || p.f.chat.journal.revision != f.chatRevision || p.store.admits != 1 {
				t.Fatal("read created Task/Chat admission, replay or replacement")
			}
		})
	}
}

func TestSelectedCodexReadWireRejectsTargetAndMalformedBeforeProvider(t *testing.T) {
	_, f, endpoint, _ := selectedReadConnectorFixture(t, true)
	for _, raw := range []string{`{"threadId":"other"}`, `{"turnId":"other"}`, `{"includeResult":null}`, `{"includeResult":true,"includeResult":false}`, `{"includeResult":"true"}`} {
		out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(raw)})
		if err != nil || out.Status != "refused" || len(out.Data) != 0 || f.publication.f.task.Pipe.Launches.Load() != 0 {
			t.Fatal("malformed request reached provider", raw, out, err)
		}
	}
	out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{OperationID: "effect", Body: []byte(`{}`)})
	if err != nil || out.Status != "refused" || f.publication.f.task.Pipe.Launches.Load() != 0 {
		t.Fatal("read accepted effect identity", out, err)
	}
}

func TestSelectedCodexReadWireSealsOriginalReaderAndRefusesWithdrawnOwnerBeforeIO(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		t.Run(map[bool]string{false: "original-reader", true: "withdrawn"}[withdraw], func(t *testing.T) {
			s, f, endpoint, _ := selectedReadConnectorFixture(t, true)
			s.codexRead.Reader = codexclient.SelectedPort(thread.ReaderFunc(func(context.Context, thread.Request) (*thread.Response, error) {
				t.Fatal("registered route replaced original reader")
				return nil, task.ErrUnknown
			}))
			if withdraw {
				_, _ = s.root.rootState().Withdraw()
			}
			out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
			if err != nil || withdraw && (out.Status == "ok" || f.publication.f.task.Pipe.Launches.Load() != 0) || !withdraw && out.Status != "ok" {
				t.Fatal("reader/owner fence failed", out, err)
			}
		})
	}
}

func TestSelectedCodexReadWireFencesLatePublicationAndInvalidResult(t *testing.T) {
	gone := envelope.Outcome{Status: "unavailable", Code: "TASK_UNAVAILABLE"}
	unproved := envelope.Outcome{Status: "unknown", Code: "TASK_OBSERVATION_UNKNOWN"}
	for mode, want := range map[string]envelope.Outcome{
		"withdraw": gone, "reference": gone, "authority": gone, "lease-expired": gone,
		"crossed": unproved, "crossed-host": unproved, "session": unproved, "invocation": unproved, "retained": unproved, "oversize": unproved,
		"running-text": unproved, "running-evidence": unproved, "evidence": unproved, "lost": unproved, "private-error": unproved,
		"refused": {Status: "refused", Code: "TASK_STATE_REFUSED"},
	} {
		t.Run(mode, func(t *testing.T) {
			_, f, endpoint, _ := selectedReadConnectorFixture(t, true, func(s *computerConnector, f *taskReadSourceFixture, out *thread.Response) error {
				switch mode {
				case "withdraw":
					_, _ = s.root.rootState().Withdraw()
				case "reference":
					s.root.mu.Lock()
					s.root.task().Read.TurnID = "other"
					s.root.mu.Unlock()
				case "authority":
					s.root.mu.Lock()
					s.root.task().Codex.HostGeneration++
					s.root.mu.Unlock()
				case "crossed":
					out.Selection.Reference.TurnID = "other"
				case "crossed-host":
					out.Selection.Binding.HostID = "other"
				case "session":
					out.Selection.Reference.SessionID = "session"
				case "invocation":
					out.Selection.Reference.InvocationID = "invocation"
				case "running-text":
					out.Lifecycle, out.ResultEvidence = "running", ""
				case "running-evidence":
					out.Lifecycle, out.Text = "running", ""
				case "evidence":
					out.ResultEvidence = "retained"
				case "refused":
					return task.ErrState
				case "retained":
					out.Retained = true
				case "oversize":
					out.Text = strings.Repeat("x", 65537)
				case "lost":
					return task.ErrUnknown
				case "private-error":
					return &thread.Failure{Code: "private provider detail"}
				case "lease-expired":
					f.publication.store.clock.now = f.publication.store.clock.now.Add(time.Minute)
				}
				return nil
			})
			out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(`{"includeResult":true}`)})
			if err != nil || out.Status != want.Status || out.Code != want.Code || len(out.Data) != 0 || f.factories.Load() != 1 || f.publication.f.task.Pipe.Launches.Load() != 1 {
				t.Fatal("late failure disclosed or replaced", out, err)
			}
		})
	}
}

// The owner is compared whole before the provider is asked, so a changed grant
// or pair never reaches it, nor does a slot that is no longer current.
func TestSelectedCodexReadWireRefusesAChangedOwnerWithoutAskingTheReader(t *testing.T) {
	for _, mode := range []string{"authority", "reference", "withdraw", "closed"} {
		t.Run(mode, func(t *testing.T) {
			asked := 0
			s, _, endpoint, opened := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
				original := f.selectReader(t)
				s.codexRead = selectedRead("codex", thread.ReaderFunc(func(ctx context.Context, in thread.Request) (*thread.Response, error) {
					asked++
					if _, bounded := ctx.Deadline(); !bounded {
						t.Error("read outlives its lease")
					}
					return original.Read(ctx, in)
				}))
			})
			read := func() (string, string) {
				out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
				if err != nil {
					t.Fatal(err)
				}
				return out.Status, out.Code
			}
			if status, _ := read(); status != "ok" || asked != 1 {
				t.Fatal("original owner refused", status, asked)
			}
			switch mode {
			case "authority":
				s.root.mu.Lock()
				s.root.task().Codex.ComputerGeneration++
				s.root.mu.Unlock()
			case "reference":
				s.root.mu.Lock()
				s.root.task().Read.ThreadID = "other"
				s.root.mu.Unlock()
			case "withdraw":
				_, _ = s.root.rootState().Withdraw()
			case "closed":
				// The publication still stands; only the slot stopped being current.
				if out, err := s.Close(context.Background(), "close-read", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding}); err != nil || !out.Closed {
					t.Fatal("close", out, err)
				}
			}
			if status, code := read(); status != "unavailable" || code != "TASK_UNAVAILABLE" || asked != 1 {
				t.Fatal("changed owner reached the reader", status, code, asked)
			}
		})
	}
}

// The desktop's own check amends the publication a connector serves. Its proofs
// are no part of what the selected read is sealed to: the read goes on over the
// slot it was opened on and over a new one, whether or not a reader was claimed
// before.
func TestSelectedCodexReadWireHoldsWhenProofsJoinThePublication(t *testing.T) {
	for name, first := range map[string]bool{"claimed before": true, "not claimed yet": false} {
		t.Run(name, func(t *testing.T) {
			s, f, endpoint, opened := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
				// Every read claims, as the native runtime does.
				s.codexRead = selectedRead("codex", thread.ReaderFunc(func(ctx context.Context, in thread.Request) (*thread.Response, error) {
					claimed, err := f.publication.f.profile.SelectPublishedCodexRead(ctx, f.input)
					if err != nil {
						return nil, err
					}
					return claimed.Read(ctx, in)
				}))
			})
			read := func(when string) {
				t.Helper()
				out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(`{"includeResult":true}`)})
				if err != nil || out.Status != "ok" {
					t.Fatal(when, out, err)
				}
			}
			if first {
				read("before the proofs")
			}
			p := f.publication
			source := p.metadata
			proof := func(kind string) *settings.Control {
				return &settings.Control{Kind: kind, Protocol: source.Protocol, BaseSchemaSHA256: source.HandoffSchemaSHA256, SchemaSHA256: strings.Repeat("9", 64)}
			}
			facts := p.sourceFacts(t, &source, &sourcect.ReadReference{ThreadID: "thread-exact", TurnID: "turn-1"})
			facts.Controls = &settings.Controls{ExecutableSHA256: source.ExecutableSHA256,
				Message: proof(codexclient.MessageSchemaKind), Interrupt: proof(codexclient.InterruptSchemaKind)}
			amendment := publication.Amendment{Root: s.root.root, Select: func(ctx context.Context, approval authority.Approval) (any, error) {
				return container.TaskCarrier(s.root.peer.ProfileId, s.root.taskCurrentSource).Carry(ctx, facts, approval)
			}}
			amended, err := amendment.Amend(context.Background(), publication.AmendCommand{Publication: s.root.known().Publication})
			if held := s.root.task().Codex; err != nil || !amended.Amended || held.Message == (codexclient.MessageQualification{}) || held.Interrupt == (codexclient.InterruptQualification{}) {
				t.Fatal("the publication was not amended with its proofs", amended, err, held)
			}
			read("on the slot opened before them")
			read("again")
			if out, err := s.Close(context.Background(), "close-read", wire.ComputerConnectorClose{Binding: opened.Endpoint.Binding}); err != nil || !out.Closed {
				t.Fatal("close", out, err)
			}
			again, err := s.Open(context.Background(), "connector-open-again", wire.ComputerConnectorOpen{Publication: p.ingress.receipt(), RuntimeId: "runtime", ConnectorGeneration: "2", LaunchDigest: strings.Repeat("b", 64)})
			if err != nil || again.CodexRead == nil {
				t.Fatal("open again", again, err)
			}
			read("on a slot opened after them")
		})
	}
}

// A reader that answers nothing proves nothing.
func TestSelectedCodexReadWireAbsentAnswerStaysUnknown(t *testing.T) {
	_, _, endpoint, _ := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
		f.selectReader(t)
		s.codexRead = selectedRead("codex", thread.ReaderFunc(func(context.Context, thread.Request) (*thread.Response, error) {
			return nil, nil
		}))
	})
	out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
	if err != nil || out.Status != "unknown" || out.Code != "TASK_OBSERVATION_UNKNOWN" || len(out.Data) != 0 {
		t.Fatal("absent answer was settled", out, err)
	}
}

func TestSelectedCodexReadWireOnlyTheCodexSlotAdvertisesARead(t *testing.T) {
	for _, mode := range []string{"other-host", "no-reader", "unpublished"} {
		t.Run(mode, func(t *testing.T) {
			_, _, endpoint, opened := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
				s.codexRead = selectedRead("codex", f.selectReader(t))
				switch mode {
				case "other-host":
					s.codexRead.HostID = "other"
				case "no-reader":
					s.codexRead.Reader = nil
				case "unpublished":
					s.root.mu.Lock()
					s.root.task().Read = nil
					s.root.mu.Unlock()
				}
			})
			if opened.CodexRead != nil || endpoint.methods[selectedCodexReadMethod].Handle != nil {
				t.Fatal("ineligible read was advertised")
			}
		})
	}
}

// Open's tail after the launch publication must not write slot state the
// selected Codex read route reads without the admission. Run under -race.
func TestSelectedCodexReadRouteDoesNotRaceTheOpenTail(t *testing.T) {
	f := newTaskReadSourceFixture(t)
	p := f.publication
	f.input.HostID, p.f.task.Pipe.Selection.Binding.HostID = "codex", "codex"
	endpoint := &connectorEndpointFixture{}
	ctx := context.Background()
	s := readConnector(t, f, endpoint)
	s.codexRead = selectedRead("codex", f.selectReader(t))
	var readers *connectorUnadmittedReaders
	endpoint.afterPublish = func(published []byte) {
		readers = startConnectorUnadmittedReaders(published, func([]byte) {
			_, _ = endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
		})
	}
	root := "/private/tmp/lifecycle"
	in := wire.ComputerConnectorOpen{Publication: p.ingress.receipt(), RuntimeId: "runtime", ConnectorGeneration: "1", LaunchDigest: strings.Repeat("b", 64),
		LifecycleRoot: &root}
	opened, err := s.Open(ctx, "connector-open", in)
	calls := readers.join(t)
	if err != nil || opened == nil || opened.CodexRead == nil || opened.LaunchFile == nil || calls == 0 {
		t.Fatal("open with a reachable codex read route", opened, err, calls)
	}
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
}

const readBuildID = "development"

type computerConnector struct {
	*container.Connector
	root      *ComputerIngress
	codexRead *selection.HostRead
}

type connectorEndpointFixture struct {
	value        wire.ComputerConnectorEndpoint
	methods      map[string]envelope.Method
	afterPublish func([]byte)
}

func readConnector(t *testing.T, f *taskReadSourceFixture, endpoint *connectorEndpointFixture) *computerConnector {
	t.Helper()
	p := f.publication
	journal := readConnectorJournal{p.store}
	p.ingress.store = journal
	s := &computerConnector{root: p.ingress}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	start := func(_ context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (computerclient.ConnectorTransport, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: binding, SocketPath: "/fixture/connector.sock", Token: strings.Repeat("a", 64)}
		endpoint.methods = methods
		return endpoint, nil
	}
	// The profile has no mutation owner or shell, as on a read-only launch.
	var err error
	s.Connector, err = container.ComputerConnector(ctx, s.root.shared(), s.root.root, s.root.typed,
		func() mutationsvc.Writer { return mutationsvc.Writer{} }, func() processsvc.Writer { return processsvc.Writer{} },
		func() computercapability.ShellSelection { return nil },
		func() *selection.HostRead { return s.codexRead }, func() *handoffsvc.Run { return nil }, readBuildID, journal, p.store.clock, start, nil, journal)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func selectedRead(hostID string, reader thread.Reader) *selection.HostRead {
	return &selection.HostRead{HostID: hostID, Reader: codexclient.SelectedPort(reader)}
}

func (s *computerConnector) Open(ctx context.Context, operation string, in wire.ComputerConnectorOpen) (*wire.ComputerConnectorOpened, error) {
	if envelope.ValidateValue("ComputerConnectorOpen", in) != nil {
		return nil, workspacect.StoreUnavailable()
	}
	command := session.OpenCommand{OperationID: operation, Publication: mapping.PublicationFromWire(in.Publication), RuntimeID: in.RuntimeId,
		ConnectorGeneration: in.ConnectorGeneration, LaunchDigest: in.LaunchDigest, LifecycleRoot: in.LifecycleRoot}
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
	acknowledge := func(recovery string) (string, error) {
		receipt.Recovery, closed.Recovery = recovery, &recovery
		return connectorinfra.Digest{}.CloseDigest(receipt)
	}
	_, err := session.For(s.Service, acknowledge).Close(ctx, session.CloseCommand{OperationID: operation, Binding: receipt.Binding, OriginalStopParent: parent,
		Ordinary: in.Reason == nil, OwnerStop: in.Reason != nil && *in.Reason == "owner_stop",
		OwnerID: id.OwnerID, ComputerID: id.ComputerID})
	if err != nil {
		return nil, err
	}
	return closed, nil
}

func (e *connectorEndpointFixture) PublishLaunch(_ context.Context, data []byte) (string, string, error) {

	digest := sha256.Sum256(data)
	if e.afterPublish != nil {
		e.afterPublish(data)
	}
	return filepath.Join(filepath.Dir(e.value.SocketPath), "computer-go-launch.json"), hex.EncodeToString(digest[:]), nil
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

func (e *connectorEndpointFixture) Close(context.Context) error { return nil }
