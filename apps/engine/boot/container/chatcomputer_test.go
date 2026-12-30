package container

// Controlled aggregate: real Chat lifecycle, browser adapter and result store;
// only journal persistence and the physical browser boundary are scripted.
// This is not native storage, DOM, installed-provider or delivery acceptance.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	browser "github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	continuity "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/taskfixture"
	"github.com/legrch/farol/tests/support/workspacefixture"
)

// chatRoot is the scripted physical root that the journal and the results share.
var chatRoot = journal.Root{Device: 1, Inode: 3, OwnerUID: 501}

type chatComputerJournal struct {
	revision uint64
	entries  []repo.JournalEntry
	fail     string
	// hook runs once, inside the next commit.
	hook func()
}

func (j *chatComputerJournal) OpenFresh(_ context.Context, s journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: s, Root: chatRoot}, nil
}

func (j *chatComputerJournal) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	if w.PreviousRevision != j.revision {
		return nil, errors.New("controlled revision conflict")
	}
	j.revision = w.Revision
	j.entries = append(j.entries, w.Entry)
	if hook := j.hook; hook != nil {
		j.hook = nil
		hook()
	}
	if w.Entry.Kind == j.fail {
		return nil, errors.New("controlled publication ACK lost")
	}
	return &repo.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*chatComputerJournal) Retire(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

type chatComputerClock struct{}

func (chatComputerClock) NowMillis() uint64 { return 1 }

type chatComputerPhysical struct {
	account       bridge.AccountObservation
	sends         int
	observes      int
	prepares      int
	distinctViews bool
	verifyHook    func()
	prompt        string // of the last Send
}

func (p *chatComputerPhysical) Exchange(_ context.Context, c bridge.Command) (bridge.Reply, error) {
	switch r := c.(type) {
	case bridge.PrepareCommand:
		p.prepares++
		view := "view"
		if p.distinctViews {
			view = fmt.Sprintf("view-%d", r.Lease.SlotOrdinal)
		}
		state, cid := "home", ""
		if r.Target.Mode == "owned-saved" {
			state, cid = "bound", r.Target.ConversationID
		}
		return bridge.PreparedReply{Readiness: "ready", Saved: state == "bound", Binding: bridge.Binding{ProviderState: state, Lease: r.Lease, ViewID: view, ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration, ConversationID: cid}}, nil
	case bridge.VerifySendCommand:
		if p.verifyHook != nil {
			p.verifyHook()
		}
		fact := func(value string) bridge.ControlFact {
			return bridge.ControlFact{Value: value, Literal: value, Source: "public-control"}
		}
		connector := bridge.ControlFact{Source: "unknown"}
		if r.Requested.ToolsEnabled {
			connector = fact(r.Requested.ConnectorID)
		}
		return bridge.VerifiedReply{Verification: bridge.Verification{Account: p.account, Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: bridge.SelectionFacts{Model: fact(r.Requested.ModelID), Effort: fact(r.Requested.Effort), Mode: fact(r.Requested.Mode), Connector: connector, ObservedAtMillis: 1}, IntentDigest: r.IntentDigest, EvidenceID: "proof-" + r.Binding.Lease.Identity.OperationID, PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID}}, nil
	case bridge.SendCommand:
		p.sends++
		p.prompt = r.Prompt
		return bridge.SentReply{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: "submitted"}, nil
	case bridge.ObserveCommand:
		p.observes++
		e := bridge.Observation{Binding: r.Binding, Sequence: r.AfterSequence + 1, ObservedAtMillis: 1, UserTurnID: "user-" + r.Binding.Lease.Identity.TurnID, ReplyID: "reply-" + r.Binding.Lease.Identity.TurnID}
		switch r.AfterSequence {
		case 0:
			e.Kind = "accepted"
			if r.Binding.ProviderState == "home" {
				e.ProviderConversationID = "conversation-" + r.Binding.Lease.Identity.TaskID
			}
		case 1:
			e.Kind, e.SegmentID, e.Text = "answer-delta", "first", "Useful before tool. "
		case 2:
			e.Kind, e.SegmentID, e.Text = "answer-delta", "after", "Continued after read."
		case 3:
			e.Kind = "completed"
		case 4:
			e.Kind = "quiescent"
		default:
			return bridge.ObservedReply{}, nil
		}
		return bridge.ObservedReply{Events: []bridge.Observation{e}}, nil
	default:
		return nil, errors.New("unexpected controlled browser command")
	}
}

type chatComputerFixture struct {
	ingress  *ChatIngress
	service  *chatlifecycle.Service
	journal  *chatComputerJournal
	physical *chatComputerPhysical
}

func newChatComputerFixture(t *testing.T) *chatComputerFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	scope := journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	physical := &chatComputerPhysical{}
	adapter, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, physical, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := result.NewMemory(ctx, chatRoot, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	journal := &chatComputerJournal{}
	service, err := chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: adapter, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	ingress, err := NewChatIngress(service, wire.Context{ProfileId: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	return &chatComputerFixture{ingress: ingress, service: service, journal: journal, physical: physical}
}

func chatComputerInput(tools bool) wire.ChatCreate {
	selection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "controlled-account", ModelId: "controlled-model", Effort: "low", Mode: "standard", ToolsEnabled: tools}
	if tools {
		selection.ConnectorId = "connector"
		selection.ConnectorGrantId = "grant"
	}
	return wire.ChatCreate{Required: wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true, Connector: tools}, SessionId: "session", Prompt: "Controlled useful conversation", Selection: selection, Resolution: wire.BrowserResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", ConfigSHA256: strings.Repeat("a", 64), TranslationId: "configured", Resolved: selection}}
}

// createTurn admits one turn of input, as chat.conversation.create does, and
// answers its handle as the desktop sees it.
func createTurn(ctx context.Context, chat *ChatIngress, operation string, input wire.ChatCreate) (*wire.ChatHandle, error) {
	command := turnsvc.CreateCommand{OperationID: operation, SessionID: input.SessionId, Previous: input.PreviousHandle, Prompt: input.Prompt}
	// The members of the wire have the names of the fields of the command.
	for from, to := range map[any]any{&input.Required: &command.Required, &input.Selection: &command.Selection, &input.Resolution: &command.Resolution} {
		raw, err := json.Marshal(from)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, to); err != nil {
			return nil, err
		}
	}
	out, err := chat.Service.Create(ctx, command)
	if err != nil {
		return nil, err
	}
	b := out.Binding
	return &wire.ChatHandle{HandleId: out.Handle, Binding: wire.ChatTurnBinding{ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerId: b.OwnerID, SessionId: b.SessionID, TaskId: b.TaskID, TaskEpoch: envelope.Decimal(b.TaskEpoch), ParticipantId: b.ParticipantID, TurnId: b.TurnID, OperationId: b.OperationID, TurnGeneration: envelope.Decimal(b.TurnGeneration)}}, nil
}

func (f *chatComputerFixture) start(t *testing.T, operation string, input wire.ChatCreate) conversation.Turn {
	t.Helper()
	ctx := context.Background()
	h, err := createTurn(ctx, f.ingress, operation, input)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.ingress.Facade.PrepareNext(ctx, 10000)
	if err != nil || p.Binding.TaskID != h.Binding.TaskId {
		t.Fatal("prepare", p, err)
	}
	actual, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	if err = actual.Conversation.Send(ctx, 10000); err != nil {
		t.Fatal("send", err)
	}
	for n := 0; n < 2; n++ {
		if err = actual.Conversation.Observe(ctx, 10000); err != nil {
			t.Fatal("observe before tool", err)
		}
	}
	frames, err := actual.Conversation.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	useful := false
	for _, frame := range frames {
		if frame.Type == "response.completed" {
			t.Fatal("premature completion")
		}
		if frame.Type == "response.output_text.delta" && strings.Contains(string(frame.JSON), "Useful before tool") {
			useful = true
		}
	}
	if !useful {
		t.Fatal("missing useful text before terminal")
	}
	return actual
}

func (f *chatComputerFixture) finish(t *testing.T, h conversation.Turn) *conversation.Result {
	t.Helper()
	ctx := context.Background()
	for n := 0; n < 2; n++ {
		if err := h.Conversation.Observe(ctx, 10000); err != nil {
			t.Fatal("observe after tool", err)
		}
	}
	result, err := h.Conversation.Result(ctx)
	if err != nil || !result.Complete || result.Acknowledged {
		t.Fatal("result", result, err)
	}
	if err = h.Conversation.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal("result ACK", err)
	}
	if err = h.Conversation.Observe(ctx, 10000); err != nil {
		t.Fatal("quiescence", err)
	}
	return result
}

// Only native publication/Store persistence is doubled. Derive/Create, the
// actual repository snapshot, execution lease and workspace service all run.
type chatComputerStore struct {
	*accessrepo.Repository
	approval   authority.Approval
	clock      *computerClockFixture
	revision   uint64
	admits     int
	afterAdmit func()
	fault      string
	entries    []authority.Admission
	// onStatus runs once, inside the next approval status read.
	onStatus func()
}

// StopStatus models a fresh store with no outstanding original Stop custody.
func (s *chatComputerStore) StopStatus(context.Context) (accessrepo.StopState, error) {
	return accessrepo.StopState{}, nil
}

// StopRestricted is the connector Close view of the same fresh Stop custody.
func (s *chatComputerStore) StopRestricted(ctx context.Context) (bool, error) {
	state, err := s.StopStatus(ctx)
	return state.Restricted, err
}

func (s *chatComputerStore) Status(context.Context) (accessrepo.Status, error) {
	if hook := s.onStatus; hook != nil {
		s.onStatus = nil
		hook()
	}
	if s.fault == "status-after" && s.admits > 0 {
		return accessrepo.Status{}, errors.New("controlled status unavailable")
	}
	return accessrepo.Status{Revision: s.revision, Generation: s.approval.Generation, ApprovalPresent: true}, nil
}

func (*chatComputerStore) UpdateApproval(context.Context, uint64, authority.Approval) error {
	return errors.New("unexpected publication")
}

func (s *chatComputerStore) WithOwnerApproval(_ context.Context, inspect func(accessrepo.Status, *authority.Approval) error) error {
	a := s.approval.Clone()
	return inspect(accessrepo.Status{Revision: s.revision, Generation: a.Generation, ApprovalPresent: true}, &a)
}

func (*chatComputerStore) UpdateApprovalWithPublication(context.Context, uint64, authority.Approval, func(func() error) error) error {
	return errors.New("unexpected renewal")
}

func (*chatComputerStore) TransitionEffectSnapshot(context.Context, string, continuity.Phase, continuity.Receipt) (accessrepo.Status, error) {
	return accessrepo.Status{}, errors.New("unexpected transition")
}

func (s *chatComputerStore) Admit(ctx context.Context, revision uint64, in authority.Admission, who authority.ParticipantAdmission) (*authority.Participant, error) {
	s.admits++
	if ctx.Err() != nil || revision != s.revision {
		return nil, errors.New("controlled stale revision")
	}
	if s.fault == "refused" {
		return nil, authority.Fail("AUTHORITY_CAPABILITY_DENIED", "task-grant")
	}
	grant, err := authority.Derive(s.approval, in, s.clock.Now())
	if err != nil {
		return nil, err
	}
	participant, err := authority.Create(*grant, who)
	if err != nil {
		return nil, err
	}
	s.entries = append(s.entries, in)
	s.PutParticipant(*participant)
	s.revision++
	if s.afterAdmit != nil {
		s.afterAdmit()
	}
	switch s.fault {
	case "unknown":
		return nil, &accessrepo.CommitFailure{Unknown: true}
	case "nil":
		return nil, nil
	case "crossed":
		out := participant.Clone()
		out.ParticipantID = "foreign"
		return &out, nil
	case "unchanged-revision":
		s.revision--
	}
	return participant, nil
}

func (f *chatComputerFixture) computer(t *testing.T) (*ComputerIngress, *chatComputerStore, *workspacefixture.Workspace, *computerClockFixture) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	store := &chatComputerStore{Repository: accessrepo.New(), approval: approval, clock: clock, revision: 1}
	store.PutApproval(approval)
	native := &workspacefixture.Workspace{}
	ingress := withKnown(withClaims(&ComputerIngress{store: store, native: native, clock: clock, peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, ownerID: "owner", computerID: "computer"}), wire.ComputerAuthorityPublication{Fence: "1", StoreRevision: "1", Generation: "3"}, approval)
	ingress.attachChat(t, f.service)
	if _, err := ingress.rootState().Withdraw(); err != nil {
		t.Fatal(err)
	}
	return ingress, store, native, clock
}

func (f *chatComputerFixture) count(kind string) int {
	n := 0
	for _, e := range f.journal.entries {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

// chatComputerWireConnectOwned serves r once Chat is shared with the read
// intents.
func chatComputerWireConnectOwned(t *testing.T, f *chatComputerFixture, computer *ComputerIngress, r *owners) *taskfixture.TaskWireTestPeer {
	t.Helper()
	if err := ShareChat(f.ingress, computer.held, computer.intents); err != nil {
		t.Fatal(err)
	}
	return chatComputerWireServe(t, f, *r)
}

func chatComputerWireServe(t *testing.T, f *chatComputerFixture, served owners) *taskfixture.TaskWireTestPeer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	browser, err := BrowserExchange(ctx, f.ingress.Peer())
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	served.browser, served.connector = browser, &Connector{}
	runtime := &nativeRuntime{owners: served}
	methods, err := runtime.Methods()
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	server, err := desktopserver.New(desktopserver.Config{BuildID: "chat-computer", ProfileID: "profile", Generation: "backend", Methods: methods})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	input, send := io.Pipe()
	receive, output := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- server.Serve(ctx, input, output) }()
	t.Cleanup(func() {
		cancel()
		send.Close()
		receive.Close()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("CPU chat/computer server did not close")
		}
	})
	p := &taskfixture.TaskWireTestPeer{T: t, In: send, Out: receive, Scope: f.ingress.Peer()}
	r := p.Call("core.handshake", "", `{"protocolMajor":2,"protocolMinor":0,"buildId":"chat-computer","profileId":"profile"}`)
	if r.Result == nil || r.Result.Status != "ok" {
		t.Fatal(r)
	}
	return p
}

func chatComputerWireJSON(t *testing.T, v any) string {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}
