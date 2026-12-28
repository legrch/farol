package turn

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	chatlifecycle "github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/selection"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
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
// and what a test chooses.
func newIngress(service *chatlifecycle.Service, peer wire.Context, owner string, choose ...func(*turnsvc.Dependencies)) (*Ingress, error) {
	parts := turnsvc.Dependencies{
		Conversations: chatlifecycle.NewConversations(service),
		ProfileID:     peer.ProfileId, BackendGeneration: peer.BackendGeneration, OwnerID: owner,
		Resolver: selection.Resolver{Digests: intent.SHA256{}},
		Owners:   approval.Owners{Gate: func() domainowner.Gate { return gate.New() }},
		Consent:  consent.New(model.Browser{}),
		Clock:    &accountClock{now: 1}, NewID: envelope.NewID, Gate: gate.New(),
	}
	for _, change := range choose {
		change(&parts)
	}
	turns, err := turnsvc.New(parts)
	if err != nil {
		return nil, err
	}
	return New(Config{Facade: conversation.New(service), Peer: peer, Owner: owner, Turns: turns})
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

func newChatFixture(t *testing.T, choose ...func(*turnsvc.Dependencies)) *chatFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return newChatFixtureGate(t, ctx, gate.New(), choose...)
}

func newChatFixtureGate(t *testing.T, ctx context.Context, owner domainowner.Gate, choose ...func(*turnsvc.Dependencies)) *chatFixture {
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
	ingress, err := newIngress(service, wire.Context{ProfileId: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, "owner", choose...)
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

func (f *chatFixture) retained() int { return FixtureOf(f.ingress).Retained() }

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
	consents      *recordedConsent
	verifications int
	verify        func()
}

// recordedConsent keeps the captures that the consent beneath it made.
type recordedConsent struct {
	turnsvc.Consent
	captured []capability.CapturedModel
}

func (r *recordedConsent) Capture(ctx context.Context, cmd capability.CaptureModelCommand) (capability.CapturedModel, error) {
	captured, err := r.Consent.Capture(ctx, cmd)
	if captured != nil {
		r.captured = append(r.captured, captured)
	}
	return captured, err
}

// capture is the n-th capture of the starts, counted from the first.
func (r *recordedConsent) capture(t *testing.T, n int) *consent.Model {
	t.Helper()
	if n >= len(r.captured) {
		t.Fatal("no such capture", n, len(r.captured))
	}
	captured, ok := r.captured[n].(*consent.Model)
	if !ok || captured == nil {
		t.Fatal("ordinary startup retained another capture", r.captured[n])
	}
	return captured
}

func newChatStartFixture(t *testing.T, choose ...func(*turnsvc.Dependencies)) *chatStartFixture {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return newChatStartFixtureGate(t, ctx, gate.New(), choose...)
}

func newChatStartFixtureGate(t *testing.T, ctx context.Context, owner domainowner.Gate, choose ...func(*turnsvc.Dependencies)) *chatStartFixture {
	t.Helper()
	f := &chatStartFixture{clock: &accountClock{now: 1}, consents: &recordedConsent{}}
	choose = append(choose, func(d *turnsvc.Dependencies) {
		d.Clock = f.clock
		f.consents.Consent, d.Consent = d.Consent, f.consents
	})
	f.chatFixture = newChatFixtureGate(t, ctx, owner, choose...)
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

// published is a turn that the contract admits beside the ingress.
func published(b conversation.Binding) conversation.Input {
	w := chatInput(false)
	return conversation.Input{Binding: b, Required: conversation.RequiredControls{Model: true, Effort: true, Mode: true}, Selection: conversation.Selection(chosen(w.Selection)), Resolution: publishedResolution(w.Resolution), Prompt: w.Prompt}
}

func publishedResolution(w wire.BrowserResolution) conversation.ModelResolution {
	r := resolution(w)
	return conversation.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: conversation.Selection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}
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
