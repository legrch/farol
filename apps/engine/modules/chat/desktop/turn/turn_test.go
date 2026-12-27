package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/start"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/model"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/result"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Controlled composition: the actual Chat lifecycle, browser adapter, result
// store, model resolver, account owner and model policy run; journal publication
// and the physical browser boundary are scripted. This is not native storage,
// DOM, installed-provider or delivery acceptance.

// newIngress composes the adapter as boot does, but over a fixed account clock
// that the start fixture replaces with its own.
func newIngress(facade *conversation.Facade, peer wire.Context, owner string) (*Ingress, error) {
	consents := consent.New(model.Browser{})
	starts := start.New(start.Dependencies{
		Resolver: selection.Resolver{Digests: intent.SHA256{}},
		Owners:   approval.Owners{Gate: func() domainowner.Gate { return gate.New() }},
		Consent:  consents,
		NewID:    envelope.NewID,
	})
	return New(Config{Facade: facade, Peer: peer, Owner: owner, Starts: starts, Consent: consents, Clock: &accountClock{now: 1}})
}

type accountClock struct{ now uint64 }

func (c *accountClock) NowMillis() uint64 { return c.now }

func accountSnapshot() bridge.AccountObservation {
	return bridge.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 1, ExpiresAtMillis: 100}
}

// startModel is the configured policy and compiled browser profile every
// controlled start uses.
func startModel() wire.ChatStart {
	low, standard := "low", "standard"
	return wire.ChatStart{
		Policy:    wire.ChatModelPolicy{DefaultHarness: "browser", Harnesses: []wire.ChatHarnessPolicy{{Name: "browser", DefaultModel: "chatgpt", Models: []wire.ChatConfiguredModel{{Alias: "chatgpt", Model: "controlled-model", DefaultEffort: &low}}}}},
		Requested: wire.ChatModelRequest{Effort: &low, Mode: &standard},
		Profiles:  []wire.ChatBrowserModelProfile{{Id: "configured", Executor: "browser", RuntimeModel: "controlled-model", ModelId: "controlled-model", DefaultEffort: "low", Mode: "standard", Efforts: []wire.ChatModelEffort{{Requested: "low", Resolved: "low"}}, Required: wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true}}},
	}
}

func wireJSON(t *testing.T, v any) string {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	return string(b)
}

type chatJournal struct {
	revision uint64
	entries  []repo.JournalEntry
	fail     string
	after    func(string)
}

func (j *chatJournal) OpenFresh(_ context.Context, s journal.Scope) (*repo.JournalHead, error) {
	return &repo.JournalHead{Scope: s}, nil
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
		j.after(w.Entry.Kind)
	}
	if w.Entry.Kind == j.fail {
		return nil, errors.New("controlled publication ACK lost")
	}
	return &repo.JournalReceipt{Write: w}, nil
}

type chatClock struct{}

func (chatClock) NowMillis() uint64 { return 1 }

type chatPhysical struct {
	account       bridge.AccountObservation
	sends         int
	observes      int
	prepares      int
	distinctViews bool
	verifyHook    func()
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
	ingress  *Ingress
	service  *chatlifecycle.Service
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
	retained, err := result.NewMemory(ctx, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	journal := &chatJournal{}
	service, err := chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: owner, Journal: journal, Browser: adapter, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: codec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	ingress, err := newIngress(conversation.New(service), wire.Context{ProfileId: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	return &chatFixture{ingress: ingress, service: service, journal: journal, physical: physical}
}

func chatInput(tools bool) wire.ChatCreate {
	selection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: "controlled-account", ModelId: "controlled-model", Effort: "low", Mode: "standard", ToolsEnabled: tools}
	if tools {
		selection.ConnectorId = "connector"
		selection.ConnectorGrantId = "grant"
	}
	return wire.ChatCreate{Required: wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true, Connector: tools}, SessionId: "session", Prompt: "Controlled useful conversation", Selection: selection, Resolution: wire.BrowserResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", ConfigSHA256: strings.Repeat("a", 64), TranslationId: "configured", Resolved: selection}}
}

func (f *chatFixture) start(t *testing.T, operation string, input wire.ChatCreate) Handle {
	t.Helper()
	ctx := context.Background()
	h, err := f.ingress.create(ctx, operation, input)
	if err != nil {
		t.Fatal(err)
	}
	p, err := f.ingress.facade.PrepareNext(ctx, 10000)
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

func (f *chatFixture) finish(t *testing.T, h Handle) *conversation.Result {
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

func (f *chatFixture) count(kind string) int {
	n := 0
	for _, e := range f.journal.entries {
		if e.Kind == kind {
			n++
		}
	}
	return n
}

type chatStartFixture struct {
	*chatFixture
	clock         *accountClock
	verifications int
	verify        func()
}

func newChatStartFixture(t *testing.T) *chatStartFixture {
	t.Helper()
	f := &chatStartFixture{chatFixture: newChatFixture(t), clock: &accountClock{now: 1}}
	f.ingress.clock = f.clock
	f.physical.account = accountSnapshot()
	f.physical.verifyHook = func() {
		f.verifications++
		if f.verify != nil {
			f.verify()
		}
	}
	return f
}

func chatStartInput() wire.ChatStart {
	model := startModel()
	observed := accountSnapshot()
	return wire.ChatStart{SessionId: "session", Prompt: "Controlled ordinary first turn", Policy: model.Policy, Profiles: model.Profiles, Requested: model.Requested, ConfirmedPrincipalKey: observed.PrincipalKey,
		Observation: wire.BrowserAccountObservation{State: observed.State, Source: observed.Source, PrincipalKey: observed.PrincipalKey, ObservedAtMillis: envelope.Decimal(observed.ObservedAtMillis), ExpiresAtMillis: envelope.Decimal(observed.ExpiresAtMillis)}}
}

func (f *chatStartFixture) effects() [4]int {
	return [4]int{f.physical.prepares, f.verifications, f.physical.sends, f.physical.observes}
}

func (f *chatStartFixture) startOrdinary(t *testing.T, operation string) wire.ChatStarted {
	t.Helper()
	out, err := f.ingress.start(context.Background(), operation, chatStartInput())
	if err != nil || out == nil || envelope.ValidateValue("ChatStarted", out) != nil {
		t.Fatal("compound ordinary start", out, err)
	}
	return *out
}

func (f *chatStartFixture) owned(t *testing.T, h wire.ChatHandle) Handle {
	t.Helper()
	actual, err := f.ingress.Get(h.HandleId)
	if err != nil || actual.Wire() != h {
		t.Fatal("exact retained owner", actual, err)
	}
	return actual
}

func (f *chatStartFixture) prepare(t *testing.T, h wire.ChatHandle) Handle {
	t.Helper()
	actual := f.owned(t, h)
	p, err := f.ingress.facade.PrepareNext(context.Background(), 10000)
	if err != nil || p == nil || p.Binding != actual.Binding {
		t.Fatal("prepare original owner", p, err)
	}
	return actual
}

func chatStartFollowInput(started wire.ChatStarted, previous wire.ChatHandle) wire.ChatCreate {
	return wire.ChatCreate{SessionId: previous.Binding.SessionId, PreviousHandle: &previous.HandleId, Prompt: "Controlled ordinary follow-up", Required: started.Required, Selection: started.Selection, Resolution: started.Resolution}
}

func (f *chatStartFixture) follow(t *testing.T, started wire.ChatStarted, operation string) wire.ChatHandle {
	t.Helper()
	h, err := f.ingress.create(context.Background(), operation, chatStartFollowInput(started, started.Handle))
	if err != nil || h == nil {
		t.Fatal("follow admitted through existing create", h, err)
	}
	return *h
}

func chatStartAssertNoComputer(t *testing.T, f *chatStartFixture) {
	t.Helper()
	for _, kind := range []string{"promote-conversation", "request-computer", "resolve-computer"} {
		if f.count(kind) != 0 {
			t.Fatal("ordinary startup used a Computer/read-intent transition", kind)
		}
	}
}

func chatStartWireCall(t *testing.T, s *Ingress, method, operation string, body any) (*envelope.Outcome, error) {
	t.Helper()
	return chatStartWireCallContext(context.Background(), t, s, method, operation, body)
}

func chatStartWireCallContext(ctx context.Context, t *testing.T, s *Ingress, method, operation string, body any) (*envelope.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	route, exists := s.Methods()[method]
	if !exists || route.Handle == nil {
		t.Fatal("compound Chat wire route missing", method)
	}
	return route.Handle(ctx, envelope.Request{RequestID: "chat-start-test", OperationID: operation, Body: raw})
}

// countdownContext stays live for a fixed number of Err observations and is
// cancelled afterwards, so a sweep visits every cancellation point in order.
type countdownContext struct {
	context.Context
	left int
}

func (c *countdownContext) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

func chatAccountAuthorizationInput() conversation.Input {
	w := chatInput(false)
	w.Selection.AccountId = strings.Repeat("c", 64)
	w.Resolution.Resolved = w.Selection
	return conversation.Input{
		Binding:   conversation.Binding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 1},
		Required:  conversation.RequiredControls{Model: w.Required.Model, Effort: w.Required.Effort, Mode: w.Required.Mode},
		Selection: Selection(w.Selection), Resolution: Resolution(w.Resolution), Prompt: w.Prompt,
	}
}

func chatAccountAuthorizationScope(b conversation.Binding) client.AccountScope {
	return client.AccountScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID}
}

func chatAccountAuthorizationObservation() domainapproval.AccountObservation {
	s := accountSnapshot()
	return domainapproval.AccountObservation{State: s.State, Source: s.Source, PrincipalKey: s.PrincipalKey, ObservedAtMillis: s.ObservedAtMillis, ExpiresAtMillis: s.ExpiresAtMillis}
}

func chatAccountAuthorizationApproval(t *testing.T, scope client.AccountScope) (*client.ApprovedAccount, *approval.Service, *accountClock) {
	t.Helper()
	clock := &accountClock{now: 1}
	owner, err := approval.New(scope, &gate.Mutex{}, clock)
	if err != nil {
		t.Fatal("account approval service", err)
	}
	// This is the explicit owner approval in trusted test setup. A declared
	// account ID and browser observation alone do not mint a private Grant.
	const approvalID = "explicit-account-approval"
	grant, err := owner.Approve(context.Background(), approval.ApproveCommand{ApprovalID: approvalID, ExpectedRevision: 0, Observation: chatAccountAuthorizationObservation()})
	if err != nil {
		t.Fatal("explicit approval", err)
	}
	return &client.ApprovedAccount{Grant: grant.Grant, ApprovalID: approvalID}, owner, clock
}

func chatAccountAuthorizationCapture(t *testing.T, account *client.ApprovedAccount, input conversation.Input) conversation.SendAuthorization {
	t.Helper()
	a, err := authorization(consent.New(model.Browser{}), account, input.Binding, input.Selection.AccountID, nil)
	if err != nil || a == nil {
		t.Fatal("capture authorization", a, err)
	}
	return a
}

func chatAccountAuthorizationPromote(t *testing.T, f *chatFixture, input conversation.Input, a conversation.SendAuthorization) *conversation.Handle {
	t.Helper()
	ctx := context.Background()
	// Capability factory only: this never constructs or executes a Computer read
	// and does not exercise the future authorized typed Create integration.
	r, err := f.ingress.facade.AdmitReadIntent(ctx, input.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal("private Chat admission", err)
	}
	h, err := f.ingress.facade.StageReadIntent(ctx, r, input, a)
	if err != nil || h == nil {
		t.Fatal("capture final Send authorization", h, err)
	}
	if err := h.Confirm(ctx, func() bool { return true }); err != nil {
		t.Fatal("queue the captured turn", err)
	}
	if f.physical.prepares != 0 || f.physical.sends != 0 || f.physical.observes != 0 {
		t.Fatal("capability factory performed a browser effect")
	}
	return h
}

func chatAccountAuthorizationPrepare(t *testing.T, f *chatFixture, binding conversation.Binding) *conversation.Prepared {
	t.Helper()
	p, err := f.ingress.facade.PrepareNext(context.Background(), 10000)
	if err != nil || p == nil || p.Binding != binding {
		t.Fatal("prepare exact Chat turn", p, err)
	}
	return p
}

func finishTurn(t *testing.T, h *conversation.Handle) *conversation.Result {
	t.Helper()
	ctx := context.Background()
	for range 4 {
		if err := h.Observe(ctx, 10000); err != nil {
			t.Fatal("injected acceptance/completion observation", err)
		}
	}
	r, err := h.Result(ctx)
	if err != nil || r == nil || !r.Complete || r.Acknowledged || r.Outcome != "completed" || r.ConversationID == "" {
		t.Fatal("completed result before ACK", r, err)
	}
	if err := h.Acknowledge(ctx, r.ResultID); err != nil {
		t.Fatal("business result ACK", err)
	}
	if err := h.Observe(ctx, 10000); err != nil {
		t.Fatal("injected quiescence/settlement", err)
	}
	if err := h.WithState(ctx, func(s conversation.State) error {
		if !s.DeliveryAcknowledged || !s.LifecycleSettled || !s.Released || !s.FollowReady {
			t.Fatal("Follow before actual ACK/settlement/release", s)
		}
		return nil
	}); err != nil {
		t.Fatal("settled first turn", err)
	}
	return r
}

func assertRefusedSend(t *testing.T, f *chatFixture, h *conversation.Handle, binding conversation.Binding, sends int) {
	t.Helper()
	ctx := context.Background()
	r, err := h.Result(ctx)
	if err != nil || r == nil || r.Binding != binding || r.Outcome != "failed" || r.Code != "SEND_NOT_SENT" || r.Complete || r.Acknowledged || f.physical.sends != sends {
		t.Fatal("known final refusal or physical Send count changed", r, f.physical.sends, err)
	}
	if sends == 0 && (r.ConversationID != "" || r.UserTurnID != "" || r.ReplyID != "" || r.Text != "") {
		t.Fatal("never-sent result invented provider output", r)
	}
	entries, prepares, observes := len(f.journal.entries), f.physical.prepares, f.physical.observes
	// This explicit prohibited replay probe must refuse locally, with no new
	// verification, journal write or Exchange Send. It is not a provider retry.
	err = h.Send(ctx, 10000)
	var failure *conversation.Failure
	if !errors.As(err, &failure) || failure.Retry != "never" || f.physical.sends != sends || f.physical.prepares != prepares || f.physical.observes != observes || len(f.journal.entries) != entries {
		t.Fatal("known refusal admitted a replay", err)
	}
}

func readChatStateFixture(t *testing.T, s *Ingress, h wire.ChatHandle) wire.ChatState {
	t.Helper()
	raw, err := json.Marshal(wire.ChatHandleRequest{HandleId: h.HandleId})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Methods()["chat.conversation.state"].Handle(context.Background(), envelope.Request{RequestID: "state-read", Body: raw})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ChatState", out.Data) != nil {
		t.Fatal(out, err)
	}
	var result wire.ChatState
	if err = json.Unmarshal(out.Data, &result); err != nil {
		t.Fatal(err)
	}
	if result.Handle != h {
		t.Fatal("state selected another handle", result)
	}
	return result
}
