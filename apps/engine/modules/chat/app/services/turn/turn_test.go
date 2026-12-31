package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	"github.com/legrch/farol/tests/support/memoryresults"
)

// The registry's own tests run over scripted conversations. The account
// authorization runs in the actual Chat lifecycle, browser adapter, result store
// and account owner; journal publication and the physical browser are scripted.

// scriptedLive is one live conversation that answers what a test wants. step runs
// inside every call, named after it.
type scriptedLive struct {
	name string
	err  error
	step func(ctx context.Context, call string)
	sent int
	// state is what WithConversation shows, under the conversation's own name.
	state domainconversation.State
}

func scriptedAdmission(binding turn.TurnBinding) *scriptedLive {
	return &scriptedLive{state: domainconversation.State{Binding: binding}}
}

func (l *scriptedLive) Admission() (turn.TurnBinding, bool) { return l.state.Binding, true }

func (l *scriptedLive) run(ctx context.Context, call string) error {
	if l.step != nil {
		l.step(ctx, call)
	}
	return l.err
}

func (l *scriptedLive) Send(ctx context.Context, _ uint64) error {
	l.sent++
	return l.run(ctx, "send")
}

func (l *scriptedLive) Observe(ctx context.Context, _ uint64) error { return l.run(ctx, "observe") }

func (l *scriptedLive) Result(ctx context.Context) (*domainconversation.Result, error) {
	if err := l.run(ctx, "result"); err != nil {
		return nil, err
	}
	return &domainconversation.Result{Binding: l.state.Binding, ResultID: l.name}, nil
}

func (l *scriptedLive) AcknowledgeResult(ctx context.Context, b turn.TurnBinding, _ string) error {
	if b != l.state.Binding {
		return turn.Correlation
	}
	return l.run(ctx, "acknowledge")
}

// scriptedChats admits scripted conversations. Without live it admits none.
type scriptedChats struct {
	live      capability.LiveConversation
	err       error
	calls     []string
	inputs    []domainconversation.Input
	previous  capability.LiveConversation
	authorize capability.SendAuthorization
	admitting func()

	prepared   *turn.TurnBinding
	prepareErr error
	preparing  func()
}

func (c *scriptedChats) admit(call string, input domainconversation.Input) (capability.LiveConversation, error) {
	c.calls = append(c.calls, call)
	c.inputs = append(c.inputs, input)
	if live, ok := c.live.(*scriptedLive); ok {
		live.state.Binding = input.Binding
	}
	if c.admitting != nil {
		c.admitting()
	}
	return c.live, c.err
}

func (c *scriptedChats) Create(_ context.Context, input domainconversation.Input) (capability.LiveConversation, error) {
	return c.admit("create", input)
}

func (c *scriptedChats) CreateAuthorized(_ context.Context, input domainconversation.Input, authorize capability.SendAuthorization) (capability.LiveConversation, error) {
	c.authorize = authorize
	return c.admit("authorized", input)
}

func (c *scriptedChats) Follow(_ context.Context, previous capability.LiveConversation, input domainconversation.Input) (capability.LiveConversation, error) {
	c.previous = previous
	return c.admit("follow", input)
}

func (c *scriptedChats) PrepareNext(context.Context, uint64) (*turn.TurnBinding, error) {
	if c.preparing != nil {
		c.preparing()
	}
	return c.prepared, c.prepareErr
}

// scriptedConsent captures a new value for each start and binds a guard that
// allows every Send.
type scriptedConsent struct {
	silent, mute bool
	bindErr      error
	captured     []*int
	bound        []capability.BindConversationCommand
}

func (c *scriptedConsent) Capture(context.Context, capability.CaptureModelCommand) (capability.CapturedModel, error) {
	if c.silent {
		return nil, nil
	}
	captured := new(int)
	c.captured = append(c.captured, captured)
	return captured, nil
}

func (c *scriptedConsent) Bind(cmd capability.BindConversationCommand) (capability.SendGuard, error) {
	if c.mute || c.bindErr != nil {
		return nil, c.bindErr
	}
	c.bound = append(c.bound, cmd)
	return allowed{}, nil
}

type allowed struct{}

func (allowed) Authorize(context.Context, capability.SendCurrent) error { return nil }

// willing resolves and approves whatever it is asked.
type willing struct{}

func (willing) Resolve(_ selection.TaskPolicy, _ selection.ModelRequest, _ []selection.BrowserProfile, principal string) (*selection.Capture, error) {
	return &selection.Capture{Selection: selection.Selection{AccountID: principal, ModelID: "model"}, Resolution: selection.ModelResolution{TranslationID: "translation"}, Required: selection.RequiredControls{Model: true}}, nil
}

func (willing) Open(account.Scope, client.AccountClock) (client.AccountOwner, error) {
	return willing{}, nil
}

func (willing) Approve(context.Context, string, uint64, approval.AccountObservation) (client.AccountGrant, error) {
	return willing{}, nil
}

func (willing) WithCurrent(_ context.Context, _ account.Scope, _ string, _ approval.AccountObservation, inspect func(account.Approval) error) error {
	return inspect(account.Approval{})
}

// triedGate is a gate that a test can try.
type triedGate struct{ sync.Mutex }

// registry is one service over scripted conversations. Its IDs count up.
type registry struct {
	*Service
	chats   *scriptedChats
	consent *scriptedConsent
	// gate is the registry's own.
	gate *triedGate
}

func newRegistry(t *testing.T) *registry {
	t.Helper()
	r := &registry{chats: &scriptedChats{live: &scriptedLive{name: "first"}}, consent: &scriptedConsent{}, gate: &triedGate{}}
	minted := 0
	var err error
	r.Service, err = New(Dependencies{
		Conversations: r.chats, ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner",
		Resolver: willing{}, Owners: willing{}, Consent: r.consent, Clock: &accountClock{now: 1}, Gate: r.gate, Pages: &triedGate{},
		NewID: func() (string, error) { minted++; return fmt.Sprintf("id-%d", minted), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// retain keeps a conversation under handle, as a peer does.
func (r *registry) retain(handle string, binding turn.TurnBinding, live capability.LiveConversation, beforeSend func(context.Context) error) error {
	_, err := For(r.Service, live, beforeSend).Retain(context.Background(), RetainCommand{Handle: handle, Binding: binding})
	return err
}

func (r *registry) create(t *testing.T, operation string) *CreateResult {
	t.Helper()
	out, err := r.Create(context.Background(), CreateCommand{OperationID: operation, SessionID: "session"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (r *registry) start(t *testing.T, operation string) *StartResult {
	t.Helper()
	out, err := r.Start(context.Background(), started(operation))
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func started(operation string) StartCommand {
	return StartCommand{OperationID: operation, SessionID: "session", Observation: approval.AccountObservation{PrincipalKey: "principal"}}
}

// free fails the test while the registry's gate is held.
func (r *registry) free(t *testing.T, during string) {
	t.Helper()
	if !r.gate.TryLock() {
		t.Error("the registry was held during", during)
		return
	}
	r.gate.Unlock()
}

type accountClock struct{ now uint64 }

func (c *accountClock) NowMillis() uint64 { return c.now }

func accountSnapshot() bridge.AccountObservation {
	return bridge.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 1, ExpiresAtMillis: 100}
}

// chatRoot is the scripted physical root that the journal and the results share.
var chatRoot = journal.Root{Device: 1, Inode: 3, OwnerUID: 501}

type chatJournal struct {
	revision uint64
	entries  []repo.JournalEntry
	fail     string
	after    func(string)
}

func (j *chatJournal) OpenFresh(_ context.Context, s journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: s, Root: chatRoot}, nil
}

func (j *chatJournal) Commit(_ context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	// The cancel of a preparation that was not handed out takes its place.
	undoes := w.Entry.Kind == "cancel" && w.Revision == j.revision && j.entries[len(j.entries)-1].Effect == "prepare"
	if w.PreviousRevision != j.revision && !undoes {
		return nil, errors.New("controlled revision conflict")
	}
	j.revision = w.Revision
	j.entries = append(j.entries, w.Entry)
	if j.after != nil {
		j.after(string(w.Entry.Kind))
	}
	if string(w.Entry.Kind) == j.fail {
		return nil, errors.New("controlled publication ACK lost")
	}
	return &repo.JournalReceipt{Write: w}, nil
}

// No case here retires through the scripted journal.
func (*chatJournal) Retire(context.Context, journal.RetirementWrite) (*journal.RetirementReceipt, error) {
	return nil, errors.New("controlled journal retires nothing")
}

type chatClock struct{}

func (chatClock) NowMillis() uint64 { return 1 }

type chatPhysical struct {
	account       bridge.AccountObservation
	sends         int
	observes      int
	prepares      int
	distinctViews bool
	// prepared is the conversation the last prepared page shows.
	prepared   string
	verifyHook func()
	// unsent: no desktop is given a command.
	unsent bool
}

func (p *chatPhysical) Exchange(_ context.Context, c bridge.Command) (bridge.Reply, error) {
	if p.unsent {
		return nil, client.ErrNotHandedOut
	}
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
		p.prepared = cid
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

type chatFixture struct {
	service  *lifecycle.Capability
	journal  *chatJournal
	physical *chatPhysical
}

func newChatFixture(t *testing.T) *chatFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return newChatFixtureGate(t, ctx, gate.New())
}

func newChatFixtureGate(t *testing.T, ctx context.Context, owner domainowner.Gate) *chatFixture {
	t.Helper()
	scope := journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	physical := &chatPhysical{}
	adapter, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, physical, chatClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := memoryresults.New(ctx, chatRoot, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	journal := &chatJournal{}
	service, err := lifecycle.New(ctx, scope, lifecycle.Dependencies{Gate: owner, Journal: journal, Browser: adapter, Results: retained, ResultBytesLimit: lifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	return &chatFixture{service: service, journal: journal, physical: physical}
}

func (f *chatFixture) follow(ctx context.Context, previous capability.LiveConversation, input domainconversation.Input) (capability.LiveConversation, error) {
	return f.service.Follow(ctx, previous, input)
}

func finishTurn(t *testing.T, h capability.LiveConversation) *domainconversation.Result {
	t.Helper()
	ctx := context.Background()
	for range 4 {
		if err := h.Observe(ctx, 10000); err != nil {
			t.Fatal("injected acceptance/completion observation", err)
		}
	}
	r, err := h.Result(ctx)
	if err != nil || r == nil || !r.Complete || r.Acknowledged || r.Outcome != "completed" || r.ProviderConversationID == "" {
		t.Fatal("completed result before ACK", r, err)
	}
	if err := acknowledgeOn(ctx, h, r.ResultID); err != nil {
		t.Fatal("business result ACK", err)
	}
	if err := h.Observe(ctx, 10000); err != nil {
		t.Fatal("injected quiescence/settlement", err)
	}
	if err := h.WithConversation(ctx, func(s domainconversation.State) error {
		if !s.DeliveryAcknowledged || !s.LifecycleSettled || !s.Released || !s.FollowReady {
			t.Fatal("Follow before actual ACK/settlement/release", s)
		}
		return nil
	}); err != nil {
		t.Fatal("settled first turn", err)
	}
	return r
}

func assertRefusedSend(t *testing.T, f *chatFixture, h capability.LiveConversation, binding turn.TurnBinding, sends int) {
	t.Helper()
	ctx := context.Background()
	r, err := h.Result(ctx)
	if err != nil || r == nil || r.Binding != binding || r.Outcome != "failed" || r.Code != "SEND_NOT_SENT" || r.Complete || r.Acknowledged || f.physical.sends != sends {
		t.Fatal("known final refusal or physical Send count changed", r, f.physical.sends, err)
	}
	if sends == 0 && (r.ProviderConversationID != "" || r.ProviderUserTurnID != "" || r.ProviderReplyID != "" || r.Text != "") {
		t.Fatal("never-sent result invented provider output", r)
	}
	entries, prepares, observes := len(f.journal.entries), f.physical.prepares, f.physical.observes
	// This explicit prohibited replay probe must refuse locally, with no new
	// verification, journal write or Exchange Send. It is not a provider retry.
	err = h.Send(ctx, 10000)
	if err == nil || f.physical.sends != sends || f.physical.prepares != prepares || f.physical.observes != observes || len(f.journal.entries) != entries {
		t.Fatal("known refusal admitted a replay", err)
	}
}

// acknowledgeOn takes the delivery of a result as its admitted recipient.
func acknowledgeOn(ctx context.Context, c capability.LiveConversation, resultID string) error {
	binding, _ := c.Admission()
	return c.AcknowledgeResult(ctx, binding, resultID)
}
