package container

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/browser"
	chatcodec "github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/result"
	computerpeer "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	intentdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	accessrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/access"
	wire "github.com/legrch/farol/gen/desktop/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/ipc"
	desktopserver "github.com/legrch/farol/pkg/server"
	"github.com/legrch/farol/tests/support/mapping"
	"github.com/legrch/farol/tests/support/memoryresults"
	"github.com/legrch/farol/tests/support/readintent"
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
	if string(w.Entry.Kind) == j.fail {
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
	service  *chatlifecycle.Capability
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
	retained, err := memoryresults.New(ctx, chatRoot, scope, result.TextLimits())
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

// heldTurn is a retained turn as a program reaches it: its handle and the
// service of the turns.
type heldTurn struct {
	id    string
	turns *turnsvc.Service
}

func (h heldTurn) Send(ctx context.Context) error {
	_, err := h.turns.Send(ctx, turnsvc.SendCommand{Handle: h.id})
	return err
}

func (h heldTurn) Observe(ctx context.Context, deadline uint64) error {
	_, err := h.turns.Observe(ctx, turnsvc.ObserveCommand{Handle: h.id, DeadlineMillis: deadline})
	return err
}

func (h heldTurn) Events(ctx context.Context) ([]stream.Frame, error) {
	out, err := h.turns.ReadEvents(ctx, turnsvc.ReadEventsQuery{Handle: h.id})
	if err != nil {
		return nil, err
	}
	return out.Frames, nil
}

func (h heldTurn) State(ctx context.Context) (domainconversation.State, error) {
	out, err := h.turns.State(ctx, turnsvc.StateQuery{Handle: h.id})
	if err != nil {
		return domainconversation.State{}, err
	}
	return out.State, nil
}

// prepare gives the oldest queued turn its page, which is the given one's: a Send
// of a turn nobody holds asks for the page and sends nothing.
func (f *chatComputerFixture) prepare(t *testing.T, id string) {
	t.Helper()
	ctx := context.Background()
	other, err := envelope.NewID()
	if err != nil {
		t.Fatal(err)
	}
	written := len(f.journal.entries)
	out, err := f.ingress.Service.Send(ctx, turnsvc.SendCommand{Handle: other})
	if err != nil || out.Sent {
		t.Fatal("prepare", out, err)
	}
	state, err := (heldTurn{id, f.ingress.Service}).State(ctx)
	if err != nil {
		t.Fatal("prepare", err)
	}
	for _, entry := range f.journal.entries[written:] {
		if entry.Kind == "prepared" && entry.Binding == state.Binding {
			return
		}
	}
	t.Fatal("prepare: the page went elsewhere", f.journal.entries[written:])
}

func (f *chatComputerFixture) start(t *testing.T, operation string, input wire.ChatCreate) heldTurn {
	t.Helper()
	ctx := context.Background()
	h, err := createTurn(ctx, f.ingress, operation, input)
	if err != nil {
		t.Fatal(err)
	}
	f.prepare(t, h.HandleId)
	actual := heldTurn{h.HandleId, f.ingress.Service}
	if err = actual.Send(ctx); err != nil {
		t.Fatal("send", err)
	}
	for n := 0; n < 2; n++ {
		if err = actual.Observe(ctx, 10000); err != nil {
			t.Fatal("observe before tool", err)
		}
	}
	frames, err := actual.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	useful := false
	for _, frame := range frames {
		if strings.Contains(string(frame.Data), "response.completed") {
			t.Fatal("premature completion")
		}
		if strings.Contains(string(frame.Data), "response.output_text.delta") && strings.Contains(string(frame.Data), "Useful before tool") {
			useful = true
		}
	}
	if !useful {
		t.Fatal("missing useful text before terminal")
	}
	return actual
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
	ingress, store, native, clock := f.unpublished(t)
	ingress.publish(wire.ComputerAuthorityPublication{StoreRevision: "1", SettingsRevision: "1", PublishOperationId: "publication"}, store.approval, false)
	return ingress, store, native, clock
}

// unpublished is computer before its first publication, its fence withdrawn
// once.
func (f *chatComputerFixture) unpublished(t *testing.T) (*ComputerIngress, *chatComputerStore, *workspacefixture.Workspace, *computerClockFixture) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	store := &chatComputerStore{Repository: accessrepo.New(), approval: approval, clock: clock, revision: 1}
	store.PutApproval(approval)
	native := &workspacefixture.Workspace{}
	ingress := withClaims(&ComputerIngress{store: store, native: native, approvals: systemclock.System{}, peer: wire.Context{ProfileId: "profile", BackendGeneration: "backend"}, ownerID: "owner", computerID: "computer"})
	ingress.attachChat(t, f.service)
	if _, err := ingress.rootState().Withdraw(); err != nil {
		t.Fatal(err)
	}
	return ingress, store, native, clock
}

func (f *chatComputerFixture) count(kind string) int {
	n := 0
	for _, e := range f.journal.entries {
		if string(e.Kind) == kind {
			n++
		}
	}
	return n
}

// chatComputerWireConnectOwned serves r once Chat is shared with the read
// intents.
func chatComputerWireConnectOwned(t *testing.T, f *chatComputerFixture, computer *ComputerIngress, r *container) *taskfixture.TaskWireTestPeer {
	t.Helper()
	if err := ShareChat(f.ingress, computer.held, computer.intents); err != nil {
		t.Fatal(err)
	}
	return chatComputerWireServe(t, f, r)
}

func chatComputerWireServe(t *testing.T, f *chatComputerFixture, served *container) *taskfixture.TaskWireTestPeer {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	browser, err := BrowserExchange(ctx, f.ingress.Peer())
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	served.chat().browser, served.computer().connector = browser, &Connector{}
	runtime := served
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

// readOnlyPeer is the desktop's side of one read-only ChatGPT task over the real
// owners: the prepared task in a state directory, Computer's intent and read
// route, Chat's turns and the pipe.
type readOnlyPeer struct {
	*taskfixture.TaskWireTestPeer
	ingress *ComputerIngress
	f       *chatComputerFixture
	store   *chatComputerStore
	files   *workspacefixture.Workspace
	facts   wire.ChatTaskFacts
	at      wire.ComputerAuthorityPublication
}

const readOnlyTaskID = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

func newReadOnlyPeer(t *testing.T) *readOnlyPeer {
	t.Helper()
	f := newChatComputerFixture(t)
	computer, store, native, _ := f.computer(t)
	computer.setAccountClock(&readintent.Clock{Now: 1})
	f.physical.account = readintent.Snapshot()
	directory := t.TempDir()
	state := func(open func(string) error) error { return open(directory) }
	r := container{chats: chatOwners{conversations: f.ingress}, computers: computerOwners{ingress: computer}}
	if err := r.openOperations(state, "test"); err != nil {
		t.Fatal(err)
	}
	return &readOnlyPeer{TaskWireTestPeer: chatComputerWireConnectOwned(t, f, computer, &r), ingress: computer, f: f, store: store, files: native, at: computer.receipt(), facts: readOnlyFacts()}
}

// readOnlyFacts is the desktop's saying of a verified setup over "work".
func readOnlyFacts() wire.ChatTaskFacts {
	account, build, work, generation := strings.Repeat("c", 64), "test", "work", "3"
	return wire.ChatTaskFacts{BuildId: "test", Settings: &wire.ChatTaskSettings{Account: &account, AccountBuildId: &build, ComputerGeneration: "3",
		VerifiedWorkspaceId: &work, VerifiedGeneration: &generation, Workspaces: []wire.ChatTaskWorkspace{{WorkspaceId: "work", Identified: true}}}}
}

func (p *readOnlyPeer) prepare() wire.ChatReadonlyPrepared {
	return taskfixture.TaskWireTestData[wire.ChatReadonlyPrepared](p.T, p.Call("chat.readonly.prepare", "readonly-prepare", chatComputerWireJSON(p.T, wire.ChatReadonlyPrepare{
		OperationId: readOnlyTaskID, SessionId: "session", TurnId: "readonly-turn", WorkspaceId: "work", WorkspaceLabel: "Work", RelativePath: "note.md", Publication: p.at, Facts: p.facts,
	})), "ChatReadonlyPrepared")
}

func (p *readOnlyPeer) approve() {
	in := readintent.Account(intentdomain.Receipt{})
	taskfixture.TaskWireTestData[wire.Empty](p.T, p.Call("chat.readonly.approve", "readonly-approve", chatComputerWireJSON(p.T, wire.ChatReadonlyApprove{
		OperationId: readOnlyTaskID, ConfirmedPrincipalKey: in.ConfirmedPrincipalKey, Observation: in.Observation})), "Empty")
}

func (p *readOnlyPeer) asked(operation string) wire.Response {
	in := readintent.Model(intentdomain.Receipt{})
	return p.Call("chat.readonly.submit", operation, chatComputerWireJSON(p.T, wire.ChatReadonlySubmit{
		OperationId: readOnlyTaskID, Facts: p.facts, Saved: true, Confirmed: true, Policy: in.Policy, Profiles: in.Profiles, Requested: in.Requested}))
}

func (p *readOnlyPeer) submit(operation string) wire.ChatReadonlySubmitted {
	return taskfixture.TaskWireTestData[wire.ChatReadonlySubmitted](p.T, p.asked(operation), "ChatReadonlySubmitted")
}

func TestAReadOnlyTaskIsSentOnceOverTheRealOwners(t *testing.T) {
	p := newReadOnlyPeer(t)
	if got := p.prepare(); got.Bytes != "4" || got.ContextCharacters != 4 || p.files.Calls != 1 || p.f.physical.prepares != 0 {
		t.Fatal(got, p.files.Calls)
	}
	if got := p.submit("without-account"); got.Code == nil || *got.Code != "CHATGPT_ACCOUNT_CONFIRMATION_INVALID" || got.Started != nil || got.Dropped {
		t.Fatal(got)
	}
	p.approve()
	got := p.submit("send")
	if got.Code != nil || got.Started == nil || got.Started.Handle.Binding.TaskId != readOnlyTaskID || got.Started.Selection.ModelId != "controlled-model" {
		t.Fatal(got)
	}
	if p.f.physical.sends != 1 || p.f.count("promote-conversation") != 1 || p.f.count("dispatch") != 1 {
		t.Fatal(p.f.physical.sends, p.f.count("dispatch"))
	}
	// The turn is the admission's own, and its message has the text Go read.
	wanted, err := rules.Compose("Work", "note.md", "test")
	if err != nil || got.Started.Handle.Binding.OperationId != "readonly-prepare" || p.f.physical.prompt != wanted.Text {
		t.Fatal(got.Started.Handle.Binding.OperationId, p.f.physical.prompt, err)
	}
	// Neither the task nor its turn is sent again.
	if again := p.asked("send-again"); again.Result == nil || again.Result.Status != "unknown" || again.Result.Code == nil || *again.Result.Code != "CHATGPT_CONVERSATION_UNCONFIRMED" {
		t.Fatal(again)
	}
	// Its progress only looks at the page.
	deadline := envelope.Decimal(uint64(time.Now().Add(10 * time.Second).UnixMilli()))
	taskfixture.TaskWireTestData[wire.Empty](t, p.Call("chat.conversation.observe", "again", chatComputerWireJSON(t, wire.ChatAction{HandleId: got.Started.Handle.HandleId, DeadlineMillis: deadline})), "Empty")
	if p.f.physical.prepares != 1 || p.f.physical.sends != 1 || p.f.physical.observes != 1 {
		t.Fatal(p.f.physical.prepares, p.f.physical.sends, p.f.physical.observes)
	}
	discard := p.Call("chat.readonly.discard", "discard", chatComputerWireJSON(t, wire.ChatReadonlyDiscard{OperationId: readOnlyTaskID}))
	if discard.Result == nil || discard.Result.Status != "refused" || discard.Result.Code == nil || *discard.Result.Code != "CHATGPT_CONVERSATION_REFUSED" {
		t.Fatal(discard)
	}
}

func TestADiscardedReadOnlyTaskLeavesNoIntent(t *testing.T) {
	p := newReadOnlyPeer(t)
	p.prepare()
	taskfixture.TaskWireTestData[wire.Empty](t, p.Call("chat.readonly.discard", "discard", chatComputerWireJSON(t, wire.ChatReadonlyDiscard{OperationId: readOnlyTaskID})), "Empty")
	if p.f.count("cancel") != 1 || p.f.count("acknowledge") != 1 {
		t.Fatal("the intent was not withdrawn")
	}
	if got := p.submit("late"); got.Code == nil || *got.Code != "CHATGPT_TASK_PREVIEW_NOT_FOUND" || p.f.physical.prepares != 0 {
		t.Fatal(got)
	}
	// A late Send of a discarded preview leaves the root usable.
	if err := p.ingress.claim("unrelated-operation"); err != nil || p.f.physical.sends != 0 {
		t.Fatal("the root was closed", err)
	}
}

// An unsupported model is a known refusal of the Send, which queues nothing and
// keeps the preview.
func TestAReadOnlyTaskOfAnUnsupportedModelIsNotSent(t *testing.T) {
	p := newReadOnlyPeer(t)
	p.prepare()
	p.approve()
	in := readintent.Model(intentdomain.Receipt{})
	in.Profiles[0].RuntimeModel = "unsupported"
	writes := len(p.f.journal.entries)
	got := taskfixture.TaskWireTestData[wire.ChatReadonlySubmitted](t, p.Call("chat.readonly.submit", "unsupported", chatComputerWireJSON(t, wire.ChatReadonlySubmit{
		OperationId: readOnlyTaskID, Facts: p.facts, Saved: true, Confirmed: true, Policy: in.Policy, Profiles: in.Profiles, Requested: in.Requested})), "ChatReadonlySubmitted")
	if got.Code == nil || *got.Code != "CHATGPT_CONVERSATION_REFUSED" || got.Started != nil || got.Dropped || len(p.f.journal.entries) != writes || p.f.physical.sends != 0 {
		t.Fatal(got)
	}
	if again := p.submit("supported"); again.Code != nil || again.Started == nil || p.f.physical.sends != 1 {
		t.Fatal(again)
	}
}

// The promotion inside chat.readonly.submit waits for Chat's writer, which here
// only a browser reply on the same pipe releases. submit leaves the pipe reader,
// so the reply is read, both requests finish and nothing is poisoned.
func TestReadIntentPromotionLetsTheBrowserReplyThatFreesChatBeRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scope := journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	peer := wire.Context{ProfileId: scope.ProfileID, BackendGeneration: scope.BackendGeneration}
	exchange, err := BrowserExchange(ctx, peer)
	if err != nil {
		t.Fatal(err)
	}
	// The composed Chat owner, over the exchange that the pipe serves.
	adapter, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, exchange, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := memoryresults.New(ctx, chatRoot, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	journal := &chatComputerJournal{}
	service, err := chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: adapter, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	ingress, err := NewChatIngress(service, peer, "owner")
	if err != nil {
		t.Fatal(err)
	}
	f := &chatComputerFixture{ingress: ingress, service: service, journal: journal, physical: &chatComputerPhysical{}}
	computer, _, _, _ := f.computer(t)
	computer.setAccountClock(&readintent.Clock{Now: 1})
	// The composed runtime shares Chat before the first admission.
	if err := ShareChat(f.ingress, computer.held, computer.intents); err != nil {
		t.Fatal(err)
	}
	served := &container{chats: chatOwners{conversations: f.ingress, browser: exchange}, computers: computerOwners{ingress: computer, connector: &Connector{}}}
	directory := t.TempDir()
	if err := served.openOperations(func(open func(string) error) error { return open(directory) }, "test"); err != nil {
		t.Fatal(err)
	}
	methods, err := served.Methods()
	if err != nil {
		t.Fatal(err)
	}
	p := taskfixture.TaskWireTestConnectMethods(t, methods, peer)
	replies := make(chan wire.Response, 8)
	go func() {
		defer close(replies)
		for {
			raw, err := ipc.ReadFrame(p.Out)
			if err != nil {
				return
			}
			var response wire.Response
			if json.Unmarshal(raw, &response) != nil {
				return
			}
			replies <- response
		}
	}()
	send := func(method, operation string, body any) string {
		id, at := p.NextID(), peer
		raw, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: &at, OperationId: taskfixture.TaskWireOptional(operation), Body: []byte(chatComputerWireJSON(t, body))}})
		if err != nil {
			t.Fatal(err)
		}
		if err := ipc.WriteFrame(p.In, raw); err != nil {
			t.Fatal("write", err)
		}
		return id
	}
	early := map[string]wire.Response{}
	// first is the one of ids that was replied to first.
	first := func(ids ...string) string {
		for {
			for _, id := range ids {
				if _, found := early[id]; found {
					return id
				}
			}
			select {
			case r, open := <-replies:
				if !open || r.Id == nil {
					t.Fatal("pipe ended")
				}
				early[*r.Id] = r
			case <-time.After(4 * time.Second):
				t.Fatal("no reply", ids)
			}
		}
	}
	await := func(id string) wire.Outcome {
		r := early[first(id)]
		if r.Result == nil || r.Result.Status != "ok" {
			t.Fatalf("request failed: %+v %+v", r.Result, r.Error)
		}
		return *r.Result
	}
	await(send("chat.readonly.prepare", "readonly-prepare", wire.ChatReadonlyPrepare{
		OperationId: readOnlyTaskID, SessionId: "session", TurnId: "readonly-turn", WorkspaceId: "work", WorkspaceLabel: "Work", RelativePath: "note.md", Publication: computer.receipt(), Facts: readOnlyFacts()}))
	account := readintent.Account(intentdomain.Receipt{})
	await(send("chat.readonly.approve", "readonly-approve", wire.ChatReadonlyApprove{OperationId: readOnlyTaskID, ConfirmedPrincipalKey: account.ConfirmedPrincipalKey, Observation: account.Observation}))
	earlier, err := createTurn(ctx, f.ingress, "earlier", chatComputerInput(false))
	if err != nil {
		t.Fatal(err)
	}
	soon := func() string {
		return envelope.Decimal(uint64(time.Now().Add(4 * time.Second).UnixMilli()))
	}
	// next asks for a command for the page, command is the one it got, and answer
	// replies to it as a page that does what it is asked.
	next := func() string { return send("chat.browser.next", "", wire.BrowserNext{DeadlineMillis: soon()}) }
	command := func(asked string) *wire.BrowserCommand {
		var got wire.BrowserNextResult
		if err := json.Unmarshal(await(asked).Data, &got); err != nil || got.Command == nil {
			t.Fatal("no browser command", err)
		}
		return got.Command
	}
	decode := func(c *wire.BrowserCommand, into any) {
		if err := json.Unmarshal(c.Body, into); err != nil {
			t.Fatal(err)
		}
	}
	fact := func(value string) wire.BrowserControlFact {
		return wire.BrowserControlFact{Source: "public-control", Value: value, Literal: value}
	}
	var sends []string
	answer := func(c *wire.BrowserCommand) string {
		var answered any
		switch c.Kind {
		case "prepare":
			var asked wire.BrowserPrepare
			decode(c, &asked)
			answered = wire.BrowserPrepared{Readiness: "ready", Binding: wire.BrowserBinding{ProviderState: "home", Lease: asked.Lease, ViewId: "view-" + asked.Lease.Identity.OperationId, ViewGeneration: asked.Lease.SlotGeneration, DocumentGeneration: asked.Lease.SlotGeneration}}
		case "verify-send":
			var check wire.BrowserVerifySend
			decode(c, &check)
			answered = wire.BrowserVerified{Verification: wire.BrowserVerification{Binding: check.Binding, Pinned: check.Requested, Required: check.Required,
				Observed:           wire.BrowserSelectionFacts{Model: fact(check.Requested.ModelId), Effort: fact(check.Requested.Effort), Mode: fact(check.Requested.Mode), Connector: wire.BrowserControlFact{Source: "unknown"}, ObservedAtMillis: "1"},
				PreviousUserTurnId: check.PreviousUserTurnId, PreviousReplyId: check.PreviousReplyId, IntentDigest: check.IntentDigest, EvidenceId: "proof-" + check.Binding.Lease.Identity.OperationId}}
			// The read-only turn is sent only for the account that was approved.
			if seen := readintent.Account(intentdomain.Receipt{}).Observation; check.Requested.AccountId == seen.PrincipalKey {
				verified := answered.(wire.BrowserVerified)
				verified.Verification.Account = &seen
				answered = verified
			}
		case "send":
			var physical wire.BrowserSend
			decode(c, &physical)
			sends = append(sends, physical.Binding.Lease.Identity.OperationId)
			answered = wire.BrowserSent{Binding: physical.Binding, VerificationId: physical.Verification.EvidenceId, Status: "submitted"}
		default:
			t.Fatal("unasked browser command", c.Kind)
		}
		body, err := json.Marshal(answered)
		if err != nil {
			t.Fatal(err)
		}
		return send("chat.browser.reply", c.CommandId, wire.BrowserReply{CommandId: c.CommandId, Kind: c.Kind, Body: body})
	}
	progress := func(operation, handle string) string {
		return send("chat.conversation.observe", operation, wire.ChatAction{HandleId: handle, DeadlineMillis: soon()})
	}
	dispatch := progress("dispatch", earlier.HandleId)
	held := command(next())
	if held.Kind != "prepare" {
		t.Fatal("first command", held.Kind)
	}
	// The preparation now holds Chat's writer until the browser answers.
	model := readintent.Model(intentdomain.Receipt{})
	promotion := send("chat.readonly.submit", "submit", wire.ChatReadonlySubmit{OperationId: readOnlyTaskID, Facts: readOnlyFacts(), Saved: true, Confirmed: true, Policy: model.Policy, Profiles: model.Profiles, Requested: model.Requested})
	await(answer(held))
	for len(sends) < 1 {
		await(answer(command(next())))
	}
	var submitted wire.ChatReadonlySubmitted
	started := func() {
		if err := json.Unmarshal(await(promotion).Data, &submitted); err != nil || submitted.Started == nil {
			t.Fatal(submitted, err)
		}
	}
	asked := next()
	queued := first(promotion, asked) == promotion
	if queued {
		// The page takes one step at a time. A turn that came during the earlier
		// one's stays queued, and the window asks for it again.
		started()
		await(dispatch)
		promotion = progress("dispatch-queued", submitted.Started.Handle.HandleId)
	}
	for await(answer(command(asked))); len(sends) < 2; {
		await(answer(command(next())))
	}
	if await(promotion); !queued {
		started()
	}
	if await(dispatch); !slices.Equal(sends, []string{earlier.Binding.OperationId, "readonly-prepare"}) {
		t.Fatal("the earlier turn went first", sends)
	}
	if computer.rootState().Unknown() || f.count("prepared") != 2 || f.count("promote-conversation") != 1 || f.count("dispatch") != 2 {
		t.Fatal("poisoned or unqueued", f.count("prepared"), f.count("promote-conversation"))
	}
}

// The requests these tests make of the read intents' owner. Production reaches
// the same owner in process, through chat.readonly.*.
type (
	readIntentAdmission struct {
		Publication               wire.ComputerAuthorityPublication
		SessionId, TaskId, TurnId string
		WorkspaceIds              []string
	}
	readApproved struct {
		Admission                intentdomain.Receipt
		ApprovalId, PrincipalKey string
	}
	readResolved struct {
		Admission  intentdomain.Receipt
		Selection  wire.BrowserSelection
		Resolution wire.BrowserResolution
		Required   wire.BrowserRequiredControls
	}
	readPromotion struct {
		Admission  intentdomain.Receipt
		Selection  wire.BrowserSelection
		Resolution wire.BrowserResolution
		Required   wire.BrowserRequiredControls
		Prompt     string
	}
	readWithdrawal struct{ Admission intentdomain.Receipt }
	readWithdrawn  struct{ Admission intentdomain.Receipt }
)

func (s *ComputerIngress) Admit(ctx context.Context, operation string, in readIntentAdmission) (*intentdomain.Receipt, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	out, err := s.intents.Admit(ctx, intentsvc.AdmitCommand{OperationID: operation, Publication: mapping.PublicationFromWire(in.Publication),
		SessionID: in.SessionId, TaskID: in.TaskId, TurnID: in.TurnId, WorkspaceIDs: in.WorkspaceIds, Digest: hex.EncodeToString(digest[:])})
	if err != nil {
		return nil, err
	}
	return &out.Receipt, nil
}

func portReadSelection(s wire.BrowserSelection) intentdomain.Selection {
	return intentdomain.Selection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountId, ModelID: s.ModelId, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorId, ConnectorGrantID: s.ConnectorGrantId}
}

func (s *ComputerIngress) promoteRead(ctx context.Context, operation string, in readPromotion) (*wire.ChatHandle, error) {
	r := in.Resolution
	out, err := s.intents.Promote(ctx, intentsvc.PromoteCommand{OperationID: operation, Receipt: in.Admission,
		Promotion: intentdomain.Promotion{Prompt: in.Prompt, Selection: portReadSelection(in.Selection),
			Resolution: intentdomain.Resolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: portReadSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationId},
			Required:   intentdomain.Controls{Model: in.Required.Model, Effort: in.Required.Effort, Mode: in.Required.Mode, Connector: in.Required.Connector}}})
	if err != nil {
		return nil, err
	}
	b := out.Handle.Binding
	return &wire.ChatHandle{HandleId: out.Handle.ID, Binding: wire.ChatTurnBinding{ProfileId: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerId: b.OwnerID, SessionId: b.SessionID, TaskId: b.TaskID, TaskEpoch: envelope.Decimal(b.TaskEpoch), ParticipantId: b.ParticipantID, TurnId: b.TurnID, OperationId: b.OperationID, TurnGeneration: envelope.Decimal(b.TurnGeneration)}}, nil
}

func (s *ComputerIngress) withdrawRead(ctx context.Context, operation string, in readWithdrawal) (*readWithdrawn, error) {
	if _, err := s.intents.Withdraw(ctx, intentsvc.WithdrawCommand{OperationID: operation, Receipt: in.Admission}); err != nil {
		return nil, err
	}
	return &readWithdrawn{Admission: in.Admission}, nil
}

func (s *ComputerIngress) setAccountClock(clock computerpeer.IntentClock) {
	s.approvals = clock
}

func (s *ComputerIngress) attachChat(t *testing.T, chat *chatlifecycle.Capability) {
	t.Helper()
	if err := intentsvc.Attach(s.intents, IntentChat(conversation.New(chat), nil)); err != nil {
		t.Fatal(err)
	}
}
