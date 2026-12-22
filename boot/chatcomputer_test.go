package boot

// Controlled aggregate: real Chat lifecycle, browser adapter and result store;
// only journal persistence and the physical browser boundary are scripted.
// This is not native storage, DOM, installed-provider or delivery acceptance.
import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatport "github.com/legrch/farol/modules/chat/app/port"
	browserport "github.com/legrch/farol/modules/chat/app/port/browser"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	chatct "github.com/legrch/farol/modules/chat/contracts/admission"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	browser "github.com/legrch/farol/modules/chat/infra/browser"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/result"
	computercapability "github.com/legrch/farol/modules/computer/app/ports/capability"
	computerpeer "github.com/legrch/farol/modules/computer/app/ports/peer"
	computerstore "github.com/legrch/farol/modules/computer/app/ports/store"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	relaysvc "github.com/legrch/farol/modules/computer/app/services/relay"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	relaydesktop "github.com/legrch/farol/modules/computer/desktop/relay"
	"github.com/legrch/farol/modules/computer/domain/authority"
	relaypeer "github.com/legrch/farol/modules/computer/infra/peer/relay"
	accessrepo "github.com/legrch/farol/modules/computer/infra/repos/access"
	"github.com/legrch/farol/transport/desktop"
)

// ChatComputerIngress is the composed Chat/Computer join as these tests hold it.
type ChatComputerIngress = relaydesktop.Adapter

type chatComputerJournal struct {
	revision uint64
	entries  []chatport.JournalEntry
	fail     string
	// hook runs once, inside the next commit.
	hook func()
}

func (j *chatComputerJournal) OpenFresh(_ context.Context, s chatport.JournalScope) (*chatport.JournalHead, error) {
	return &chatport.JournalHead{Scope: s}, nil
}
func (j *chatComputerJournal) Commit(_ context.Context, w chatport.JournalWrite) (*chatport.JournalReceipt, error) {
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
	return &chatport.JournalReceipt{Write: w}, nil
}

type chatComputerClock struct{}

func (chatComputerClock) NowMillis() uint64 { return 1 }

type chatComputerPhysical struct {
	account       browserport.AccountObservation
	sends         int
	observes      int
	prepares      int
	distinctViews bool
	verifyHook    func()
}

func (p *chatComputerPhysical) Exchange(_ context.Context, c browserport.Command) (browserport.Reply, error) {
	switch r := c.(type) {
	case browserport.PrepareCommand:
		p.prepares++
		view := "view"
		if p.distinctViews {
			view = fmt.Sprintf("view-%d", r.Lease.SlotOrdinal)
		}
		state, cid := "home", ""
		if r.Target.Mode == "owned-saved" {
			state, cid = "bound", r.Target.ConversationID
		}
		return browserport.PreparedReply{Readiness: "ready", Saved: state == "bound", Binding: browserport.Binding{ProviderState: state, Lease: r.Lease, ViewID: view, ViewGeneration: r.Lease.SlotGeneration, DocumentGeneration: r.Lease.SlotGeneration, ConversationID: cid}}, nil
	case browserport.VerifySendCommand:
		if p.verifyHook != nil {
			p.verifyHook()
		}
		fact := func(value string) browserport.ControlFact {
			return browserport.ControlFact{Value: value, Literal: value, Source: "public-control"}
		}
		connector := browserport.ControlFact{Source: "unknown"}
		if r.Requested.ToolsEnabled {
			connector = fact(r.Requested.ConnectorID)
		}
		return browserport.VerifiedReply{Verification: browserport.Verification{Account: p.account, Binding: r.Binding, Pinned: r.Requested, Required: r.Required, Observed: browserport.SelectionFacts{Model: fact(r.Requested.ModelID), Effort: fact(r.Requested.Effort), Mode: fact(r.Requested.Mode), Connector: connector, ObservedAtMillis: 1}, IntentDigest: r.IntentDigest, EvidenceID: "proof-" + r.Binding.Lease.Identity.OperationID, PreviousUserTurnID: r.PreviousUserTurnID, PreviousReplyID: r.PreviousReplyID}}, nil
	case browserport.SendCommand:
		p.sends++
		return browserport.SentReply{Binding: r.Binding, VerificationID: r.Verification.EvidenceID, Status: "submitted"}, nil
	case browserport.ObserveCommand:
		p.observes++
		e := browserport.Observation{Binding: r.Binding, Sequence: r.AfterSequence + 1, ObservedAtMillis: 1, UserTurnID: "user-" + r.Binding.Lease.Identity.TurnID, ReplyID: "reply-" + r.Binding.Lease.Identity.TurnID}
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
			return browserport.ObservedReply{}, nil
		}
		return browserport.ObservedReply{Events: []browserport.Observation{e}}, nil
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
	scope := chatport.JournalScope{ProfileID: "profile", BackendGeneration: "backend"}
	physical := &chatComputerPhysical{}
	adapter, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, physical, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := result.NewMemory(ctx, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	journal := &chatComputerJournal{}
	service, err := chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: adapter, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}})
	if err != nil {
		t.Fatal(err)
	}
	ingress, err := NewChatIngress(conversation.New(service), wire.Context{ProfileId: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, "owner")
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
func (f *chatComputerFixture) start(t *testing.T, operation string, input wire.ChatCreate) turndesktop.Handle {
	t.Helper()
	ctx := context.Background()
	h, err := turndesktop.FixtureOf(f.ingress.Ingress).Create(ctx, operation, input)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.ingress.Facade().PrepareNext(ctx, 10000)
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
func (f *chatComputerFixture) finish(t *testing.T, h turndesktop.Handle) *conversation.Result {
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
func (f *chatComputerFixture) computer(t *testing.T) (*ComputerIngress, *chatComputerStore, *computerWorkspaceFixture, *computerClockFixture) {
	t.Helper()
	clock := &computerClockFixture{now: time.UnixMilli(1900000000000)}
	approval := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 3, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/disposable", Access: authority.ReadAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, Capabilities: []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: clock.Now().Add(time.Hour)}
	store := &chatComputerStore{Repository: accessrepo.New(), approval: approval, clock: clock, revision: 1}
	store.PutApproval(approval)
	native := &computerWorkspaceFixture{}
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
func TestChatComputerRunningTurnReadThenExactReturnAndObservedContinuation(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "chat-read", chatComputerInput(true))
	ingress, store, native, _ := f.computer(t)
	ctx := context.Background()
	correlation, err := h.Conversation.ComputerContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	native.after = func() {
		if f.count("request-computer") != 1 || store.admits != 1 {
			t.Error("read preceded durable request/membership")
		}
	}
	result, call, err := ingress.readConversation(ctx, h.Conversation, *correlation, "attach-read", "relay-call", "work", "note.md")
	if err != nil || result == nil || call == nil || result.Text != "test" {
		t.Fatal("joined read", result, err)
	}
	if result.CallID != "relay-call" || result.TaskID != h.Binding.TaskID || result.ParticipantID != h.Binding.ParticipantID || result.TurnID != h.Binding.TurnID || f.count("admit") != 1 || f.count("request-computer") != 1 || f.count("resolve-computer") != 0 || store.admits != 1 || native.calls != 1 || f.physical.sends != 1 {
		t.Fatal("correlation or effect counts changed", result)
	}
	if _, _, err = ingress.readConversation(ctx, h.Conversation, *correlation, "attach-again", "relay-call", "work", "note.md"); err == nil || native.calls != 1 || store.admits != 1 {
		t.Fatal("duplicate dispatched", err)
	}
	ack := &conversation.ComputerReturn{Context: *correlation, CallID: "relay-call", Returned: true}
	if err = call.AcknowledgeReturn(ctx, ack); err != nil {
		t.Fatal("exact host return ACK", err)
	}
	if f.count("resolve-computer") != 1 {
		t.Fatal("missing committed resolve")
	}
	retained := f.finish(t, h)
	if retained.Text != "Useful before tool. Continued after read." || native.calls != 1 || f.physical.sends != 1 {
		t.Fatal("continuation", retained)
	}
	current, err := h.Conversation.Admission()
	if err != nil {
		t.Fatal(err)
	}
	if err = current.WithCurrent(ctx, func(b *chatct.TaskBinding) error {
		if b != nil {
			t.Error("terminal conversation retained admission")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
func TestChatComputerLostReturnACKKeepsCallOutstandingWithoutRepeat(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "chat-lost", chatComputerInput(true))
	ingress, store, native, _ := f.computer(t)
	ctx := context.Background()
	correlation, err := h.Conversation.ComputerContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, call, err := ingress.readConversation(ctx, h.Conversation, *correlation, "attach-lost", "relay-lost", "work", "note.md")
	if err != nil {
		t.Fatal(err)
	}
	if err = call.AcknowledgeReturn(ctx, nil); err == nil {
		t.Fatal("lost ACK settled")
	}
	changed := *correlation
	changed.Physical.DocumentGeneration++
	if err = call.AcknowledgeReturn(ctx, &conversation.ComputerReturn{Context: changed, CallID: "relay-lost", Returned: true}); err == nil {
		t.Fatal("foreign physical ACK settled")
	}
	for _, id := range []string{"relay-lost", "fresh-key"} {
		if _, _, err = ingress.readConversation(ctx, h.Conversation, *correlation, "attach-"+id, id, "work", "note.md"); err == nil {
			t.Fatal("unsettled read repeated")
		}
	}
	if err = h.Conversation.Send(ctx, 10000); err == nil {
		t.Fatal("second Send permitted")
	}
	if f.count("resolve-computer") != 0 || f.count("request-computer") != 1 || store.admits != 1 || native.calls != 1 || f.physical.sends != 1 {
		t.Fatal("unknown return changed effects")
	}
}
func TestChatComputerForeignContextAndDisabledToolsReachNoComputer(t *testing.T) {
	for _, reason := range []string{"disabled", "task", "participant", "document", "call"} {
		t.Run(reason, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "chat-foreign", chatComputerInput(reason != "disabled"))
			ingress, store, native, _ := f.computer(t)
			ctx := context.Background()
			correlation, err := h.Conversation.ComputerContext(ctx)
			if reason == "disabled" {
				if err == nil {
					t.Fatal("tool-disabled owner exposed context")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			callID := "call"
			switch reason {
			case "task":
				correlation.Binding.TaskID = "foreign"
			case "participant":
				correlation.Binding.ParticipantID = "foreign"
			case "document":
				correlation.Physical.DocumentGeneration++
			case "call":
				callID = ""
			}
			if _, _, err = ingress.readConversation(ctx, h.Conversation, *correlation, "attach", callID, "work", "note.md"); err == nil || store.admits != 0 || native.calls != 0 || f.count("request-computer") != 0 {
				t.Fatal("foreign input reached Computer", err)
			}
		})
	}
}
func TestChatComputerAdmissionUncertaintyNeverReadsOrReattaches(t *testing.T) {
	for _, reason := range []string{"unknown", "nil", "crossed", "unchanged-revision", "status-after", "cancel-after", "fence-after", "journal-unknown"} {
		t.Run(reason, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "chat-uncertain", chatComputerInput(true))
			ingress, store, native, _ := f.computer(t)
			ctx := context.Background()
			correlation, err := h.Conversation.ComputerContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			store.fault = reason
			switch reason {
			case "cancel-after":
				store.afterAdmit = func() {
					if e := h.Conversation.Cancel(ctx); e != nil {
						t.Error(e)
					}
				}
			case "fence-after":
				store.afterAdmit = func() { _, _ = ingress.rootState().Withdraw() }
			case "journal-unknown":
				f.journal.fail = "request-computer"
			}
			if _, _, err = ingress.readConversation(ctx, h.Conversation, *correlation, "attach-uncertain", "call", "work", "note.md"); err == nil || native.calls != 0 {
				t.Fatal("unknown admission read", err)
			}
			expected := 1
			if reason == "journal-unknown" {
				expected = 0
			}
			for _, id := range []string{"call", "replacement"} {
				if _, _, err = ingress.readConversation(ctx, h.Conversation, *correlation, "attach-"+id, id, "work", "note.md"); err == nil {
					t.Fatal("unknown reattachment")
				}
			}
			if store.admits != expected || native.calls != 0 || f.count("admit") != 1 || f.physical.sends != 1 {
				t.Fatal("unknown repeated effects")
			}
			// Every failure after the claim leaves the root unknown; a lost Chat
			// request never reaches the claim.
			if ingress.rootState().Unknown() != (expected == 1) || operationClaimed(ingress, "attach-uncertain") != (expected == 1) {
				t.Fatal("uncertain attachment left the root or its claim wrong", ingress.rootState().Unknown())
			}
		})
	}
}
func TestChatComputerLeaseRechecksCancellationRevocationAndOriginalDeadline(t *testing.T) {
	for _, reason := range []string{"cancel", "revoke", "deadline", "fence"} {
		t.Run(reason, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "chat-disclosure", chatComputerInput(true))
			ingress, store, native, clock := f.computer(t)
			ctx := context.Background()
			correlation, err := h.Conversation.ComputerContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			native.after = func() {
				switch reason {
				case "cancel":
					if e := h.Conversation.Cancel(ctx); e != nil {
						t.Error(e)
					}
				case "revoke":
					store.RevokeParticipant(h.Binding.ParticipantID)
				case "deadline":
					clock.now = clock.now.Add(authority.OrdinaryExecutionLifetime)
				case "fence":
					_, _ = ingress.rootState().Withdraw()
				}
			}
			result, _, err := ingress.readConversation(ctx, h.Conversation, *correlation, "attach-disclosure", "call", "work", "note.md")
			if err == nil || result != nil || native.calls != 1 || store.admits != 1 || f.count("resolve-computer") != 0 {
				t.Fatal("late data disclosed or lease reminted", result, err)
			}
		})
	}
}

// A Store refusal whose outcome is known is returned as it is: the claim is
// consumed, the root stays usable and nothing is activated.
func TestChatComputerKnownStoreRefusalDoesNotPoisonTheRoot(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "chat-refused", chatComputerInput(true))
	ingress, store, native, _ := f.computer(t)
	ctx := context.Background()
	correlation, err := h.Conversation.ComputerContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	store.fault = "refused"
	_, _, err = ingress.readConversation(ctx, h.Conversation, *correlation, "attach-refused", "call", "work", "note.md")
	var failure *authority.Failure
	if !errors.As(err, &failure) || failure.Code != "AUTHORITY_CAPABILITY_DENIED" || failure.Source != "task-grant" {
		t.Fatal("the Store refusal was replaced", err)
	}
	if store.admits != 1 || native.calls != 0 || ingress.rootState().Unknown() || ingress.rootState().Active() || !operationClaimed(ingress, "attach-refused") {
		t.Fatal("known refusal poisoned, activated or did not claim", store.admits, native.calls)
	}
}

// The claim precedes the Store admission, so a consumed operation reaches
// neither the Store nor the workspace and leaves the root known.
func TestChatComputerConsumedOperationNeverReachesTheStore(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "chat-consumed", chatComputerInput(true))
	ingress, store, native, _ := f.computer(t)
	ctx := context.Background()
	correlation, err := h.Conversation.ComputerContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = ingress.claim("consumed"); err != nil {
		t.Fatal(err)
	}
	_, _, err = ingress.readConversation(ctx, h.Conversation, *correlation, "consumed", "call", "work", "note.md")
	if err == nil || store.admits != 0 || native.calls != 0 || ingress.rootState().Unknown() || ingress.rootState().Active() {
		t.Fatal("a consumed operation reached the Store", err, store.admits, native.calls)
	}
}

// The current turn and the inactive fence are checked again after the Store
// status read, so a change during it claims nothing and reaches no admission.
func TestChatComputerChangeDuringStatusReadStopsBeforeTheClaim(t *testing.T) {
	for _, reason := range []string{"cancelled-turn", "moved-fence"} {
		t.Run(reason, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "chat-crossed", chatComputerInput(true))
			ingress, store, native, _ := f.computer(t)
			ctx := context.Background()
			correlation, err := h.Conversation.ComputerContext(ctx)
			if err != nil {
				t.Fatal(err)
			}
			store.onStatus = func() {
				if reason == "moved-fence" {
					_, _ = ingress.rootState().Withdraw()
				} else if e := h.Conversation.Cancel(ctx); e != nil {
					t.Error(e)
				}
			}
			if _, _, err = ingress.readConversation(ctx, h.Conversation, *correlation, "attach-crossed", "call", "work", "note.md"); err == nil {
				t.Fatal("changed owner was admitted")
			}
			if store.admits != 0 || native.calls != 0 || operationClaimed(ingress, "attach-crossed") || ingress.rootState().Unknown() {
				t.Fatal("changed owner reached the claim or the Store", store.admits)
			}
		})
	}
}

// The relay reads the root's clock at the attachment, not at construction.
func TestChatComputerWireAttachmentReadsTheCurrentClock(t *testing.T) {
	f := newChatComputerFixture(t)
	h := f.start(t, "late-clock", chatComputerInput(true))
	ingress, store, native, clock := f.computer(t)
	relay, err := NewChatComputerIngress(f.ingress, ingress)
	if err != nil {
		t.Fatal(err)
	}
	ingress.clock = &computerClockFixture{now: clock.Now().Add(2 * time.Hour)}
	out, err := relay.Read(context.Background(), "late-read", chatComputerWireInput(h))
	if out != nil || err == nil || store.admits != 0 || native.calls != 0 || operationClaimed(ingress, "late-read") {
		t.Fatal("the clock of construction was used", err, store.admits)
	}
}

// Large text is bounded twice before the transport writes: the nested output by
// itself, then the whole frame with its second escaping. An oversized output has
// no receipt. An oversized frame follows the seal: its receipt is kept though
// nothing disclosed it, so the call stays unsettled and its chain closed.
func TestChatComputerWireReadOutputAndFrameBounds(t *testing.T) {
	for _, bound := range []struct {
		name  string
		quote int
		code  string
		kept  bool
	}{{"output", 262144, "chat_computer_output_invalid", false}, {"frame", 261900, "chat_computer_frame_bound", true}} {
		t.Run(bound.name, func(t *testing.T) {
			f := newChatComputerFixture(t)
			h := f.start(t, "chat-bound", chatComputerInput(true))
			ingress, _, _, _ := f.computer(t)
			ingress.native = &quotedWorkspaceFixture{size: bound.quote}
			relay, err := NewChatComputerIngress(f.ingress, ingress)
			if err != nil {
				t.Fatal(err)
			}
			body := []byte(chatComputerWireJSON(t, chatComputerWireInput(h)))
			out, err := relay.Methods()["chat.computer.read"].Handle(context.Background(), desktop.Request{OperationID: "bounded-read", RequestID: "request", Body: body})
			if out != nil || err == nil || err.Error() != bound.code {
				t.Fatal("bound not applied", out != nil, err)
			}
			entry, ok := relayFixture(relay).Entry(h.ID, "relay-call")
			if !ok || entry.Attempted || entry.Settled || (entry.Receipt != computercapability.RelayReceipt{}) != bound.kept || (entry.Call != nil) != bound.kept {
				t.Fatal("record after the bound", ok, entry)
			}
		})
	}
}

// quotedWorkspaceFixture reads a file of quotes, the text that grows most with
// each JSON encoding.
type quotedWorkspaceFixture struct {
	computerWorkspaceFixture
	size int
}

func (w *quotedWorkspaceFixture) Read(ctx context.Context, in computerstore.ReadRequest) (*computerstore.ReadResponse, error) {
	out, err := w.computerWorkspaceFixture.Read(ctx, in)
	if err != nil {
		return nil, err
	}
	out.Text, out.Bytes = strings.Repeat(`"`, w.size), uint64(w.size)
	return out, nil
}

// The relay joins moved to the computer module. These keep the composition
// tests' calls over the same root.
func readIntentPolicy(a authority.Approval, ids []string) (authority.Policy, error) {
	return intentsvc.Policy(a, ids, desktop.ValidID, workspacect.StoreUnavailable)
}

// relayFixture is the owner behind one relay ingress.
func relayFixture(relay *ChatComputerIngress) relaysvc.Fixture {
	return relaysvc.FixtureOf(relay.Owner().(*relaysvc.Service))
}

// joins builds a relay owner of this root for its joins alone, without a call
// table of its own.
func (s *ComputerIngress) joins(d computerMutationDependencies) relaysvc.Fixture {
	owner, err := s.relayOwner(relaypeer.New(nil, workspacect.StoreUnavailable), computercapability.RelayMutations{Repository: d.Repository, Native: d.Native, Digester: d.Digester})
	if err != nil {
		panic(err)
	}
	return relaysvc.FixtureOf(owner)
}

// relayBinding is the port identity of one Chat binding.
func relayBinding(binding conversation.Binding) computerpeer.IntentBinding {
	return relaypeer.NewTurn(binding, nil, nil).Binding()
}

func (s *ComputerIngress) bindConversation(ctx context.Context, operation string, binding conversation.Binding, current *chatct.Current, workspaces []string) (computercapability.RelayRoute, error) {
	return s.joins(computerMutationDependencies{}).Bind(ctx, operation, relayBinding(binding), relaypeer.NewAdmission(current, workspacect.StoreUnavailable), workspaces, false)
}

func (s *ComputerIngress) readConversation(ctx context.Context, h *conversation.Handle, correlation conversation.ComputerContext, operation, callID, workspaceID, relativePath string) (*computercapability.RelayContent, *conversation.ComputerCall, error) {
	response, call, _, err := s.readConversationOnRoute(ctx, h, correlation, operation, callID, workspaceID, relativePath, nil)
	return response, call, err
}

func (s *ComputerIngress) readConversationOnRoute(ctx context.Context, h *conversation.Handle, correlation conversation.ComputerContext, operation, callID, workspaceID, relativePath string, route computercapability.RelayRoute) (*computercapability.RelayContent, *conversation.ComputerCall, computercapability.RelayRoute, error) {
	turn := relaypeer.NewTurn(correlation.Binding, h, workspacect.StoreUnavailable)
	request := computercapability.RelayInvocation{OperationID: operation, Binding: turn.Binding(), CallID: callID, WorkspaceID: workspaceID}
	response, call, route, err := s.joins(computerMutationDependencies{}).Consult(ctx, turn, relaypeer.NewCorrelation(correlation), request, relativePath, route)
	return response, relaypeer.CallOf(call), route, err
}

func TestChatIngressMethodSetAndConcurrency(t *testing.T) {
	f := newChatComputerFixture(t)
	var got []string
	for name, method := range f.ingress.Methods() {
		if method.Handle == nil || method.AfterReply != nil {
			t.Fatal("method shape changed", name)
		}
		got = append(got, fmt.Sprintf("%s %t", name, method.Concurrent))
	}
	slices.Sort(got)
	want := []string{
		"chat.caller.begin false", "chat.caller.check false", "chat.caller.claim false", "chat.caller.issue false", "chat.caller.output false", "chat.caller.return false",
		"chat.conversation.account.revoke false", "chat.conversation.cancel true", "chat.conversation.create false", "chat.conversation.events false",
		"chat.conversation.frame.ack false", "chat.conversation.observe true", "chat.conversation.prepare true", "chat.conversation.result false",
		"chat.conversation.result.ack false", "chat.conversation.resume true", "chat.conversation.send true", "chat.conversation.start false",
		"chat.conversation.state false", "chat.conversation.submission false",
	}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestCompositionRefusesAnUninitializedChatIngress(t *testing.T) {
	f := newChatComputerFixture(t)
	empty := &ChatIngress{}
	if out, err := NewChatComputerIngress(empty, &ComputerIngress{peer: f.ingress.Peer(), ownerID: f.ingress.Owner()}); out != nil || err == nil {
		t.Fatal("empty Chat ingress accepted", out, err)
	}
	if taskProfileIdentity(f.ingress.Peer(), f.ingress.Owner(), empty) {
		t.Fatal("empty Chat ingress named the profile identity")
	}
}
