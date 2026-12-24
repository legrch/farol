package container

// Real admitted connector, TaskProfile/original Codex reader, registered desktop
// transport and canonical DTOs. Persistence, clock, endpoint and provider proxy
// are controlled in-memory boundaries. No native/account/provider qualification.
import (
	"context"
	"encoding/json"
	"maps"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerrepo "github.com/legrch/farol/modules/computer/app/ports/repo"
	"github.com/legrch/farol/modules/computer/domain/authority"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/modules/task/contracts/thread"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/modules/task/domain/task"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/transport/desktop"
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
	f.input.HostID, p.f.task.pipe.selection.Binding.HostID = "codex", "codex"
	endpoint := &connectorEndpointFixture{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := composeConnector(ctx, p.ingress, readConnectorJournal{p.store}, p.store.clock, func(_ context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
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
	server, err := desktop.New(desktop.Config{BuildID: BuildID, ProfileID: endpoint.value.Binding.ProfileId, Generation: endpoint.value.Binding.BackendGeneration, Methods: endpoint.methods})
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
		in := wire.Request{Jsonrpc: "2.0", Id: wireTestID(sequence), Method: method}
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
			if opened.CodexRead == nil || f.publication.f.task.pipe.launches.Load() != 0 {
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
			if f.factories.Load() != 1 || p.f.task.pipe.launches.Load() != 1 || p.f.profile.retained().Tasks != 0 || len(p.f.task.store.ops) != 0 || p.f.task.pipe.count("thread/start") != 0 || p.f.task.pipe.count("turn/start") != 0 || p.f.chat.journal.revision != f.chatRevision || p.store.admits != 1 {
				t.Fatal("read created Task/Chat admission, replay or replacement")
			}
		})
	}
}

func TestSelectedCodexReadWireRejectsTargetAndMalformedBeforeProvider(t *testing.T) {
	_, f, endpoint, _ := selectedReadConnectorFixture(t, true)
	for _, raw := range []string{`{"threadId":"other"}`, `{"turnId":"other"}`, `{"includeResult":null}`, `{"includeResult":true,"includeResult":false}`, `{"includeResult":"true"}`} {
		out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), desktop.Request{Body: []byte(raw)})
		if err != nil || out.Status != "refused" || len(out.Data) != 0 || f.publication.f.task.pipe.launches.Load() != 0 {
			t.Fatal("malformed request reached provider", raw, out, err)
		}
	}
	out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), desktop.Request{OperationID: "effect", Body: []byte(`{}`)})
	if err != nil || out.Status != "refused" || f.publication.f.task.pipe.launches.Load() != 0 {
		t.Fatal("read accepted effect identity", out, err)
	}
}

func TestSelectedCodexReadWireSealsOriginalReaderAndRefusesWithdrawnOwnerBeforeIO(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		t.Run(map[bool]string{false: "original-reader", true: "withdrawn"}[withdraw], func(t *testing.T) {
			s, f, endpoint, _ := selectedReadConnectorFixture(t, true)
			s.root.codexRead.Reader = codexclient.SelectedPort(thread.ReaderFunc(func(context.Context, thread.Request) (*thread.Response, error) {
				t.Fatal("registered route replaced original reader")
				return nil, task.ErrUnknown
			}))
			if withdraw {
				_, _ = s.root.rootState().Withdraw()
			}
			out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
			if err != nil || withdraw && (out.Status == "ok" || f.publication.f.task.pipe.launches.Load() != 0) || !withdraw && out.Status != "ok" {
				t.Fatal("reader/owner fence failed", out, err)
			}
		})
	}
}

func TestSelectedCodexReadWireFencesLatePublicationAndInvalidResult(t *testing.T) {
	gone := desktop.Outcome{Status: "unavailable", Code: "TASK_UNAVAILABLE"}
	unproved := desktop.Outcome{Status: "unknown", Code: "TASK_OBSERVATION_UNKNOWN"}
	for mode, want := range map[string]desktop.Outcome{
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
			out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), desktop.Request{Body: []byte(`{"includeResult":true}`)})
			if err != nil || out.Status != want.Status || out.Code != want.Code || len(out.Data) != 0 || f.factories.Load() != 1 || f.publication.f.task.pipe.launches.Load() != 1 {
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
				s.root.codexRead = selectedRead("codex", thread.ReaderFunc(func(ctx context.Context, in thread.Request) (*thread.Response, error) {
					asked++
					if _, bounded := ctx.Deadline(); !bounded {
						t.Error("read outlives its lease")
					}
					return original.Read(ctx, in)
				}))
			})
			read := func() (string, string) {
				out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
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

// A reader that answers nothing proves nothing.
func TestSelectedCodexReadWireAbsentAnswerStaysUnknown(t *testing.T) {
	_, _, endpoint, _ := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
		f.selectReader(t)
		s.root.codexRead = selectedRead("codex", thread.ReaderFunc(func(context.Context, thread.Request) (*thread.Response, error) {
			return nil, nil
		}))
	})
	out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
	if err != nil || out.Status != "unknown" || out.Code != "TASK_OBSERVATION_UNKNOWN" || len(out.Data) != 0 {
		t.Fatal("absent answer was settled", out, err)
	}
}

func TestSelectedCodexReadWireOnlyTheCodexSlotAdvertisesARead(t *testing.T) {
	for _, mode := range []string{"other-host", "no-reader", "unpublished"} {
		t.Run(mode, func(t *testing.T) {
			_, _, endpoint, opened := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
				s.root.codexRead = selectedRead("codex", f.selectReader(t))
				switch mode {
				case "other-host":
					s.root.codexRead.HostID = "other"
				case "no-reader":
					s.root.codexRead.Reader = nil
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
	p.ingress.store = readConnectorJournal{p.store}
	f.input.HostID, p.f.task.pipe.selection.Binding.HostID = "codex", "codex"
	endpoint := &connectorEndpointFixture{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s, err := composeConnector(ctx, p.ingress, readConnectorJournal{p.store}, p.store.clock, func(_ context.Context, binding wire.ComputerConnectorBinding, methods map[string]desktop.Method) (connectorEndpoint, error) {
		endpoint.value = wire.ComputerConnectorEndpoint{Binding: binding, SocketPath: "/fixture/connector.sock", Token: strings.Repeat("a", 64)}
		endpoint.methods = methods
		return endpoint, nil
	}, nil, readConnectorJournal{p.store})
	if err != nil {
		t.Fatal(err)
	}
	s.root.codexRead = selectedRead("codex", f.selectReader(t))
	var readers *connectorUnadmittedReaders
	endpoint.afterPublish = func(published []byte) {
		readers = startConnectorUnadmittedReaders(published, func([]byte) {
			_, _ = endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), desktop.Request{Body: []byte(`{}`)})
		})
	}
	challenge, root := strings.Repeat("c", 64), "/private/tmp/lifecycle"
	in := wire.ComputerConnectorOpen{Publication: p.ingress.receipt(), RuntimeId: "runtime", ConnectorGeneration: "1", LaunchDigest: strings.Repeat("b", 64),
		ChallengeSha256: &challenge, LifecycleRoot: &root}
	opened, err := s.Open(ctx, "connector-open", in)
	calls := readers.join(t)
	if err != nil || opened == nil || opened.CodexRead == nil || opened.LaunchFile == nil || calls == 0 {
		t.Fatal("open with a reachable codex read route", opened, err, calls)
	}
	if err := s.Shutdown(); err != nil {
		t.Fatal(err)
	}
}

// The handoff is off unless the launch turned it on, and never reaches the host
// pipe. Sight alone registers only reads; control adds the one change served.
// Registering opens nothing.
func TestTaskHandoffIsRegisteredOnlyWhereTheLaunchTurnedItOn(t *testing.T) {
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.operation", "task.handoff.result", "task.handoff.status"}
	for name, c := range map[string]struct {
		rights delegation.HandoffRights
		want   []string
	}{
		"off":           {},
		"control alone": {rights: delegation.HandoffRights{Control: true}},
		"see":           {delegation.HandoffRights{See: true}, reads},
		"control":       {delegation.HandoffRights{See: true, Control: true}, slices.Sorted(slices.Values(append([]string{"task.handoff.create"}, reads...)))},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, endpoint, opened := selectedReadConnectorWith(t, func(s *computerConnector, _ *taskReadSourceFixture) {
				tasks := &taskArea{lifetime: context.Background(), owned: &owners{ingress: s.root},
					read: delegation.ReadLaunch{HostID: "codex", TrustedTemp: t.TempDir(), Handoff: c.rights}}
				s.root.handoff = tasks.handoff()
			})
			handoff := func(methods map[string]desktop.Method) (named []string) {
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
