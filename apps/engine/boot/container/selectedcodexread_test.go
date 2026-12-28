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
	computerrepo "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	storeport "github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	profilesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	sourcect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/delegation"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	tasklaunch "github.com/legrch/farol/apps/engine/modules/task/infra/launch"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/farol/pkg/ipc"
	desktoplifetime "github.com/legrch/farol/pkg/lifetime"
	desktopserver "github.com/legrch/farol/pkg/server"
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
	f.input.HostID, p.f.task.pipe.selection.Binding.HostID = "codex", "codex"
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
		out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(raw)})
		if err != nil || out.Status != "refused" || len(out.Data) != 0 || f.publication.f.task.pipe.launches.Load() != 0 {
			t.Fatal("malformed request reached provider", raw, out, err)
		}
	}
	out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{OperationID: "effect", Body: []byte(`{}`)})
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
			out, err := endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
			if err != nil || withdraw && (out.Status == "ok" || f.publication.f.task.pipe.launches.Load() != 0) || !withdraw && out.Status != "ok" {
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
					s.root.held.State.Lock()
					s.root.task().Read.TurnID = "other"
					s.root.held.State.Unlock()
				case "authority":
					s.root.held.State.Lock()
					s.root.task().Codex.HostGeneration++
					s.root.held.State.Unlock()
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
				s.root.held.State.Lock()
				s.root.task().Codex.ComputerGeneration++
				s.root.held.State.Unlock()
			case "reference":
				s.root.held.State.Lock()
				s.root.task().Read.ThreadID = "other"
				s.root.held.State.Unlock()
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
				s.root.codexRead = selectedRead("codex", thread.ReaderFunc(func(ctx context.Context, in thread.Request) (*thread.Response, error) {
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
			amended, err := s.root.root.Amend(context.Background(), publication.AmendCommand{Publication: s.root.known().Publication, Select: func(ctx context.Context, approval authority.Approval) (any, error) {
				return TaskCarrier(s.root.peer.ProfileId, s.root.taskCurrentSource).Carry(ctx, facts, approval)
			}})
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
		s.root.codexRead = selectedRead("codex", thread.ReaderFunc(func(context.Context, thread.Request) (*thread.Response, error) {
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
				s.root.codexRead = selectedRead("codex", f.selectReader(t))
				switch mode {
				case "other-host":
					s.root.codexRead.HostID = "other"
				case "no-reader":
					s.root.codexRead.Reader = nil
				case "unpublished":
					s.root.held.State.Lock()
					s.root.task().Read = nil
					s.root.held.State.Unlock()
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
	s, err := composeConnector(ctx, p.ingress, readConnectorJournal{p.store}, p.store.clock, func(_ context.Context, binding wire.ComputerConnectorBinding, methods map[string]envelope.Method) (connectorEndpoint, error) {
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
			_, _ = endpoint.methods[selectedCodexReadMethod].Handle(context.Background(), envelope.Request{Body: []byte(`{}`)})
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
// pipe. Sight alone registers only reads; control adds the changes. Registering
// opens nothing.
func TestTaskHandoffIsRegisteredOnlyWhereTheLaunchTurnedItOn(t *testing.T) {
	reads := []string{"task.handoff.catalogue", "task.handoff.list", "task.handoff.operation", "task.handoff.result", "task.handoff.status"}
	for name, c := range map[string]struct {
		rights tasklaunch.HandoffRights
		want   []string
	}{
		"off":           {},
		"control alone": {rights: tasklaunch.HandoffRights{Control: true}},
		"see":           {tasklaunch.HandoffRights{See: true}, reads},
		"control":       {tasklaunch.HandoffRights{See: true, Control: true}, slices.Sorted(slices.Values(append([]string{"task.handoff.create", "task.handoff.message", "task.handoff.continue", "task.handoff.stop"}, reads...)))},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, endpoint, opened := selectedReadConnectorWith(t, func(s *computerConnector, _ *taskReadSourceFixture) {
				tasks := &taskArea{lifetime: context.Background(), owned: &owners{ingress: s.root},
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
			// With no child to look at, only a launch that turned it on is unsure.
			if got, want := h.run.handedOff()(), map[bool]string{false: "none", true: "unknown"}[rights.See]; got != want {
				t.Fatal("an unfinished task", got)
			}
			methods, err := invocation.Open(bind.HandoffOwner(h.run.handoff.Owner()))
			if err != nil {
				t.Fatal(err)
			}
			if names := slices.Sorted(maps.Keys(methods)); !slices.Equal(names, []string{"task.owner.list", "task.owner.stop"}) {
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
	run       *nativeRuntime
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
	rights *tasklaunch.HandoffRights
}

// composeHandoff composes the read and the handoff through the task area, over
// the slot of one connector.
func composeHandoff(t *testing.T, prepare func(*handoffRun)) *handoffRun {
	t.Helper()
	h := &handoffRun{events: &runEvents{}}
	_, f, endpoint, _ := selectedReadConnectorWith(t, func(s *computerConnector, f *taskReadSourceFixture) {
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
		h.run = &nativeRuntime{owners: owners{ingress: s.root, conversations: profile.chat}, lifetime: desktoplifetime.NewLifetime(context.Background())}
		area := &taskArea{lifetime: context.Background(), owned: &h.run.owners}
		area.codex.Get(func() taskCodex {
			return taskCodex{codexclient.ProfileRead{HostID: "codex", Verifier: f.verifier, Now: f.input.Now},
				&codexclient.Native{Verifier: f.verifier, Clients: f.publication.f.clients}}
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
		rights := tasklaunch.HandoffRights{See: true, Control: true}
		if h.rights != nil {
			rights = *h.rights
		}
		area.compose(h.run, tasklaunch.Read{HostID: "codex", TrustedTemp: t.TempDir(), Handoff: rights})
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

// A create is admitted by a write lease of the slot. A connector composed with no
// mutation owner gives its participant no write: the create is refused before
// anything is opened, while the same slot still answers reads.
func TestTaskHandoffCreateNeedsTheWriteCapabilityOfTheSlot(t *testing.T) {
	h := composeHandoff(t, nil)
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
				pipe := h.source.publication.f.task.pipe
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
		_, err := h.run.ingress.currentCodexAuthority(context.Background(), "codex", h.source.input.ScratchRoot)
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
		h.opening = &delegation.Failure{Code: "TASK_RUNTIME_OUTCOME_UNKNOWN"}
	})
	if listed := h.list(); listed.Status != "unknown" || listed.Code == nil || *listed.Code != task.ErrUnknown.Error() {
		t.Fatal("an unknown opening was told as a plain refusal", listed)
	}
	if err := ended(t, h.closing()); !errors.Is(err, task.ErrUnknown) {
		t.Fatal("the unknown opening was lost", err)
	}
}
