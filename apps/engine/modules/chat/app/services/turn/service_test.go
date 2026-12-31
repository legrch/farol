package turn

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	domainaccount "github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/model"
)

// A missing dependency would only show at the first admission, after its operation
// was spent.
func TestNewRefusesAMissingDependency(t *testing.T) {
	whole := newRegistry(t).parts
	for name, drop := range map[string]func(*Dependencies){
		"conversations": func(d *Dependencies) { d.Conversations = nil },
		"profile":       func(d *Dependencies) { d.ProfileID = "" },
		"backend":       func(d *Dependencies) { d.BackendGeneration = "" },
		"owner":         func(d *Dependencies) { d.OwnerID = "" },
		"resolver":      func(d *Dependencies) { d.Resolver = nil },
		"owners":        func(d *Dependencies) { d.Owners = nil },
		"consent":       func(d *Dependencies) { d.Consent = nil },
		"clock":         func(d *Dependencies) { d.Clock = nil },
		"new id":        func(d *Dependencies) { d.NewID = nil },
		"gate":          func(d *Dependencies) { d.Gate = nil },
		"pages":         func(d *Dependencies) { d.Pages = nil },
	} {
		parts := whole
		drop(&parts)
		if s, err := New(parts); s != nil || err != errDependencies {
			t.Fatal(name, s, err)
		}
	}
}

// retained counts the retained turns and the operations spent.
type retained struct{ Retained, Claimed int }

func (r *registry) counts(t *testing.T) retained {
	t.Helper()
	r.parts.Gate.Lock()
	defer r.parts.Gate.Unlock()
	return retained{Retained: len(r.entries), Claimed: r.used.Len()}
}

// page is a labelled double of the turns' page: it answers the question for a page
// and stands behind every turn that sender retains.
type page struct {
	said      []string
	deadlines []uint64
	next      string
	queue     []string // answered before next
	full      bool
	nextErr   error
	sendErr   error
	asking    func() // during the question
	during    func()
	standing  func() // while the state is read
	// at is where every turn stands, and seeErr what a look at its page answers.
	at       standing
	standErr error
	seeErr   error
	// ended is the context of the last Send as it was when the Send returned.
	ended error
}

// standing is where a turn stands between its page steps. Busy: work in flight
// holds the question off.
type standing struct{ Busy, Ended, Unsent, Released, Unknown bool }

func (p *page) PrepareNext(_ context.Context, deadline uint64) (*turn.TurnBinding, error) {
	p.said, p.deadlines = append(p.said, "next"), append(p.deadlines, deadline)
	if p.asking != nil {
		p.asking()
	}
	if len(p.queue) > 0 {
		handle := p.queue[0]
		p.queue = p.queue[1:]
		return &turn.TurnBinding{TurnID: handle}, nil
	}
	if p.full {
		return nil, capability.ErrFull
	}
	if p.nextErr != nil && !errors.Is(p.nextErr, client.ErrNotHandedOut) {
		return nil, p.nextErr
	}
	return &turn.TurnBinding{TurnID: p.next}, p.nextErr
}

func (*page) Create(context.Context, domainconversation.Input) (capability.LiveConversation, error) {
	return nil, errStep
}

func (*page) CreateAuthorized(context.Context, domainconversation.Input, capability.SendAuthorization) (capability.LiveConversation, error) {
	return nil, errStep
}

func (*page) Follow(context.Context, capability.LiveConversation, domainconversation.Input) (capability.LiveConversation, error) {
	return nil, errStep
}

// paged is the conversation of one turn over that page.
type paged struct {
	capability.LiveConversation
	page   *page
	handle string
}

func (l paged) Admission() (turn.TurnBinding, bool) { return turn.TurnBinding{TurnID: l.handle}, true }

func (l paged) WithConversation(ctx context.Context, inspect func(domainconversation.State) error) error {
	p := l.page
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if p.standing != nil {
		p.standing()
	}
	if p.standErr != nil {
		return p.standErr
	}
	if p.at.Busy {
		return capability.ErrBusy
	}
	state := domainconversation.State{HasResult: p.at.Ended, Unsent: p.at.Unsent, Released: p.at.Released}
	if p.at.Unknown {
		state.Phase = string(turn.Unknown)
	}
	return inspect(state)
}

func (l paged) Observe(_ context.Context, deadline uint64) error {
	p := l.page
	p.said, p.deadlines = append(p.said, "look "+l.handle), append(p.deadlines, deadline)
	return p.seeErr
}

func (l paged) Send(ctx context.Context, deadline uint64) error {
	p := l.page
	p.said, p.deadlines = append(p.said, "send "+l.handle), append(p.deadlines, deadline)
	if p.during != nil {
		p.during()
	}
	p.ended = ctx.Err()
	return p.sendErr
}

type ticking struct{ now uint64 }

func (c *ticking) NowMillis() uint64 { c.now += 1000; return c.now }

// sender is one service whose turns all stand behind turns.
func sender(t *testing.T, turns *page) *Service {
	t.Helper()
	service := newRegistry(t).Service
	service.parts.Conversations, service.parts.Clock = turns, &ticking{}
	for _, handle := range []string{"turn", "older", "other", "one", "two", "first", "second"} {
		live, command := paged{page: turns, handle: handle}, RetainCommand{Handle: handle, Binding: turn.TurnBinding{TurnID: handle}}
		if _, err := For(service, live, nil).Retain(context.Background(), command); err != nil {
			t.Fatal(err)
		}
	}
	return service
}

func TestAServiceNeedsAllItsPorts(t *testing.T) {
	whole := newRegistry(t).parts
	for name, drop := range map[string]func(*Dependencies){
		"pages": func(d *Dependencies) { d.Pages = nil }, "turns": func(d *Dependencies) { d.Conversations = nil }, "clock": func(d *Dependencies) { d.Clock = nil },
	} {
		parts := whole
		drop(&parts)
		if service, err := New(parts); service != nil || !errors.Is(err, errDependencies) {
			t.Error(name, err)
		}
	}
}

func TestAnUnknownHandleReachesNothing(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	for name, call := range map[string]func() error{
		"send":    func() error { return r.sendPage(ctx, "none", 0) },
		"observe": func() error { return r.look(ctx, "none", 0) },
		"result":  func() error { _, err := r.Read(ctx, ReadQuery{Handle: "none"}); return err },
		"events":  func() error { _, err := r.Events(ctx, EventsQuery{Handle: "none"}); return err },
		"state":   func() error { _, err := r.State(ctx, StateQuery{Handle: "none"}); return err },
		"ack":     func() error { _, err := r.Acknowledge(ctx, AcknowledgeCommand{Handle: "none"}); return err },
		"frame":   func() error { _, err := r.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{Handle: "none"}); return err },
		"retain":  func() error { return r.retain("none", turn.TurnBinding{}, nil, nil) },
	} {
		if err := call(); err != ErrHandleRefused {
			t.Fatal(name, err)
		}
	}
}

// Every use of a retained turn can take as long as its page does. None of them may
// hold off the admission or the read of another turn.
func TestNoUseOfARetainedTurnHoldsTheRegistry(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	var ran []string
	live := &scriptedLive{step: func(_ context.Context, call string) { ran = append(ran, call); r.free(t, call) }}
	before := func(context.Context) error { ran = append(ran, "check"); r.free(t, "check"); return nil }
	if err := r.retain("live", turn.TurnBinding{}, live, before); err != nil {
		t.Fatal(err)
	}
	r.chats.prepared = &turn.TurnBinding{}
	r.chats.preparing = func() { ran = append(ran, "prepare"); r.free(t, "prepare") }
	send := r.sendPage(ctx, "live", 0)
	observe := r.look(ctx, "live", 0)
	_, read := r.Read(ctx, ReadQuery{Handle: "live"})
	_, events := r.Events(ctx, EventsQuery{Handle: "live"})
	_, state := r.State(ctx, StateQuery{Handle: "live"})
	_, ack := r.Acknowledge(ctx, AcknowledgeCommand{Handle: "live"})
	_, frame := r.AcknowledgeFrame(ctx, AcknowledgeFrameCommand{Handle: "live"})
	_, _, next := r.next(ctx, 0)
	if err := errors.Join(send, observe, read, events, state, ack, frame, next); err != nil || len(ran) != 9 {
		t.Fatal(err, ran)
	}
}

// unmodelled binds without a model, whose recheck is tested apart from the account
// and the conversation here.
type unmodelled struct{ capability.ConversationConsent }

func (u unmodelled) Bind(cmd capability.BindConversationCommand) (capability.SendGuard, error) {
	cmd.Model = nil
	return u.ConversationConsent.Bind(cmd)
}

// unissued is a Send capability that no Chat owner stands behind.
type unissued struct{}

func (unissued) AccountSnapshot(context.Context) (domainapproval.AccountObservation, error) {
	return domainapproval.AccountObservation{}, domainlifecycle.Invalid
}

func (unissued) WithCurrent(context.Context, func(turn.TurnBinding) error) error {
	return domainlifecycle.Invalid
}

// refusing is a grant whose owner refuses it before any inspection: one it never
// minted is invalid, and a copy of the one it retains is stale.
type refusing struct{ refusal error }

func (r refusing) WithCurrent(context.Context, domainaccount.Scope, string, domainapproval.AccountObservation, func(domainaccount.Approval) error) error {
	return r.refusal
}

func chatAccountAuthorizationInput() domainconversation.Input {
	chosen := selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: strings.Repeat("c", 64), ModelID: "controlled-model", Effort: "low", Mode: "standard"}
	return domainconversation.Input{
		Binding:   turn.TurnBinding{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", TaskID: "task", TaskEpoch: 1, ParticipantID: "participant", TurnID: "turn", OperationID: "operation", TurnGeneration: 1},
		Required:  selection.RequiredControls{Model: true, Effort: true, Mode: true},
		Selection: chosen, Prompt: "Controlled useful conversation",
		Resolution: selection.ModelResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", ConfigSHA256: strings.Repeat("a", 64), TranslationID: "configured", Resolved: chosen},
	}
}

func chatAccountAuthorizationScope(b turn.TurnBinding) domainaccount.Scope {
	return domainaccount.Scope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID}
}

func chatAccountAuthorizationObservation() domainapproval.AccountObservation {
	s := accountSnapshot()
	return domainapproval.AccountObservation{State: s.State, Source: s.Source, PrincipalKey: s.PrincipalKey, ObservedAtMillis: s.ObservedAtMillis, ExpiresAtMillis: s.ExpiresAtMillis}
}

func chatAccountAuthorizationApproval(t *testing.T, scope domainaccount.Scope) (*client.ApprovedAccount, *approval.Capability, *accountClock) {
	t.Helper()
	clock := &accountClock{now: 1}
	owner, err := approval.New(scope, &gate.Mutex{}, clock)
	if err != nil {
		t.Fatal("account approval service", err)
	}
	// This is the explicit owner approval in trusted test setup. A declared
	// account ID and browser observation alone do not mint a private Grant.
	const approvalID = "explicit-account-approval"
	grant, err := owner.Approve(context.Background(), approvalID, 0, chatAccountAuthorizationObservation())
	if err != nil {
		t.Fatal("explicit approval", err)
	}
	return &client.ApprovedAccount{Grant: grant, ApprovalID: approvalID}, owner, clock
}

func chatAccountAuthorizationCapture(t *testing.T, account *client.ApprovedAccount, input domainconversation.Input) capability.SendAuthorization {
	t.Helper()
	a, err := guard(unmodelled{consent.New(model.Browser{})}, approved{account: *account, model: "captured"}, input.Binding, input.Selection.AccountID)
	if err != nil || a == nil {
		t.Fatal("capture authorization", a, err)
	}
	return a
}

func chatAccountAuthorizationPromote(t *testing.T, f *chatFixture, input domainconversation.Input, a capability.SendAuthorization) *lifecycle.Conversation {
	t.Helper()
	ctx := context.Background()
	// Capability factory only: this never constructs or executes a Computer read.
	admitted, err := lifecycle.For(f.service).Admit(ctx, input.Binding, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal("private Chat admission", err)
	}
	h, err := lifecycle.For(f.service).Stage(ctx, admitted, input, a)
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

// preparedTurn is the turn a page was given to, and the conversation it shows.
type preparedTurn struct {
	Binding        turn.TurnBinding
	ConversationID string
}

func chatAccountAuthorizationPrepare(t *testing.T, f *chatFixture, binding turn.TurnBinding) preparedTurn {
	t.Helper()
	ctx := context.Background()
	p, err := f.service.PrepareNext(ctx, lifecycle.PrepareNextCommand{DeadlineMillis: 10000})
	if err != nil {
		t.Fatal("prepare exact Chat turn", err)
	}
	owner, err := f.service.PreparedOwner(ctx, lifecycle.PreparedOwnerQuery{Binding: p.Binding})
	if err != nil || owner.Binding != binding {
		t.Fatal("prepare exact Chat turn", owner, err)
	}
	return preparedTurn{Binding: owner.Binding, ConversationID: p.Binding.ConversationID}
}

// orderedGate records every acquisition of one of the two owner gates.
type orderedGate struct {
	mu   sync.Mutex
	name string
	log  *[]string
}

func (g *orderedGate) Lock() {
	g.mu.Lock()
	*g.log = append(*g.log, g.name+"+")
}

func (g *orderedGate) Unlock() {
	*g.log = append(*g.log, g.name+"-")
	g.mu.Unlock()
}

func TestChatAccountAuthorizationConstructorRejectsInvalidCapture(t *testing.T) {
	input := chatAccountAuthorizationInput()
	account, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	for _, variant := range []string{
		"nil-account", "nil-grant", "empty-approval-id", "invalid-approval-id", "long-approval-id",
		"empty-selected-account", "invalid-selected-account", "long-selected-account",
		"profile", "backend", "owner", "session", "task", "participant", "turn", "operation", "task-epoch", "turn-generation", "invalid-binding-id",
	} {
		t.Run(variant, func(t *testing.T) {
			copied, b, selected := *account, input.Binding, input.Selection.AccountID
			candidate := &copied
			switch variant {
			case "nil-account":
				copied = client.ApprovedAccount{}
			case "nil-grant":
				copied.Grant = nil
			case "empty-approval-id":
				copied.ApprovalID = ""
			case "invalid-approval-id":
				copied.ApprovalID = "bad\nid"
			case "long-approval-id":
				copied.ApprovalID = strings.Repeat("a", 121)
			case "empty-selected-account":
				selected = ""
			case "invalid-selected-account":
				selected = "bad\nid"
			case "long-selected-account":
				selected = strings.Repeat("a", 121)
			case "profile":
				b.ProfileID = ""
			case "backend":
				b.BackendGeneration = ""
			case "owner":
				b.OwnerID = ""
			case "session":
				b.SessionID = ""
			case "task":
				b.TaskID = ""
			case "participant":
				b.ParticipantID = ""
			case "turn":
				b.TurnID = ""
			case "operation":
				b.OperationID = ""
			case "task-epoch":
				b.TaskEpoch = 0
			case "turn-generation":
				b.TurnGeneration = 0
			case "invalid-binding-id":
				b.TaskID = "bad\nid"
			}
			if a, err := guard(unmodelled{consent.New(model.Browser{})}, approved{account: *candidate, model: "captured"}, b, selected); a != nil || err == nil || err.Error() != "chat_account_authorization_invalid" {
				t.Fatal("invalid capture acquired authorization", a, err)
			}
		})
	}
}

// A missing receiver and a consent without a grant are refused by the
// application capability and are pinned beside it.
func TestChatAccountAuthorizationRejectsNilAndUnissuedCurrent(t *testing.T) {
	input := chatAccountAuthorizationInput()
	account, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	a := chatAccountAuthorizationCapture(t, account, input)
	for _, test := range []struct {
		name    string
		ctx     context.Context
		current capability.SendCurrent
		want    string
	}{
		{"nil-context", nil, unissued{}, "chat_account_authorization_invalid"},
		{"nil-current", context.Background(), nil, "chat_account_authorization_invalid"},
		{"unissued-current", context.Background(), unissued{}, "chat_account_unavailable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := a(test.ctx, test.current); err == nil || err.Error() != test.want {
				t.Fatal("invalid send capability accepted", err)
			}
		})
	}
}

func TestChatAccountAuthorizationFinalDisclosureRequiresCurrentExplicitApproval(t *testing.T) {
	for _, variant := range []string{
		"matching", "unminted-grant", "copied-grant", "selected-approval-id", "selected-account",
		"scope-profile", "scope-backend", "scope-owner", "scope-session",
		"missing-observation", "unknown-observation", "changed-principal", "changed-source", "revoked", "replaced", "expired", "observation-expired",
	} {
		t.Run(variant, func(t *testing.T) {
			f := newChatFixture(t)
			input := chatAccountAuthorizationInput()
			scope := chatAccountAuthorizationScope(input.Binding)
			switch variant {
			case "scope-profile":
				scope.ProfileID = "other-profile"
			case "scope-backend":
				scope.BackendGeneration = "other-backend"
			case "scope-owner":
				scope.OwnerID = "other-owner"
			case "scope-session":
				scope.SessionID = "other-session"
			}
			account, owner, clock := chatAccountAuthorizationApproval(t, scope)
			switch variant {
			case "unminted-grant":
				account.Grant = refusing{domainapproval.Invalid}
			case "copied-grant":
				account.Grant = refusing{domainapproval.Stale}
			case "selected-approval-id":
				account.ApprovalID = "unapproved"
			case "selected-account":
				input.Selection.AccountID = strings.Repeat("d", 64)
				input.Resolution.Resolved = input.Selection
			}
			a := chatAccountAuthorizationCapture(t, account, input)
			calls := 0
			h := chatAccountAuthorizationPromote(t, f, input, capability.SendAuthorization(func(ctx context.Context, current capability.SendCurrent) error {
				calls++
				return a(ctx, current)
			}))
			f.physical.account = accountSnapshot()
			chatAccountAuthorizationPrepare(t, f, input.Binding)
			verified := 0
			f.physical.verifyHook = func() {
				verified++
				switch variant {
				case "missing-observation":
					f.physical.account = bridge.AccountObservation{}
				case "unknown-observation":
					f.physical.account.State = "unknown"
				case "changed-principal":
					f.physical.account.PrincipalKey = strings.Repeat("d", 64)
				case "changed-source":
					f.physical.account.Source = "unknown"
				case "revoked":
					if _, err := owner.Revoke(context.Background(), 1); err != nil {
						t.Fatal("revoke private approval", err)
					}
				case "replaced":
					if _, err := owner.Approve(context.Background(), "replacement-approval", 1, chatAccountAuthorizationObservation()); err != nil {
						t.Fatal("replace private approval with same principal", err)
					}
				case "expired":
					clock.now = 100
				case "observation-expired":
					f.physical.account.ObservedAtMillis = 2
					f.physical.account.ExpiresAtMillis = 50
					clock.now = 50
				}
			}
			if err := h.Send(context.Background(), 10000); err != nil {
				t.Fatal("known send settlement", err)
			}
			if verified != 1 || calls != 1 {
				t.Fatal("final private authorization boundary was bypassed", verified, calls)
			}
			if variant == "matching" {
				if f.physical.sends != 1 {
					t.Fatal("current explicit approval did not send once")
				}
				return
			}
			assertRefusedSend(t, f, h, input.Binding, 0)
			if verified != 1 || calls != 1 {
				t.Fatal("refused turn retried verification/authorization")
			}
		})
	}
}

func TestChatAccountAuthorizationRejectsCrossedStableLineage(t *testing.T) {
	for _, variant := range []string{"profile", "backend", "owner", "session", "task", "task-epoch", "participant", "same-generation-same-turn", "same-operation", "same-generation", "older-generation"} {
		t.Run(variant, func(t *testing.T) {
			f := newChatFixture(t)
			input := chatAccountAuthorizationInput()
			input.Binding.TurnGeneration = 2
			original := input
			original.Binding.TurnID, original.Binding.OperationID, original.Binding.TurnGeneration = "original-turn", "original-operation", 1
			// Give the unrelated live capability a successor-shaped turn, but
			// cross exactly one captured lineage field. Approval scope matches
			// the capture, so account freshness alone cannot explain refusal.
			switch variant {
			case "profile":
				original.Binding.ProfileID = "other-profile"
			case "backend":
				original.Binding.BackendGeneration = "other-backend"
			case "owner":
				original.Binding.OwnerID = "other-owner"
			case "session":
				original.Binding.SessionID = "other-session"
			case "task":
				original.Binding.TaskID = "other-task"
			case "task-epoch":
				original.Binding.TaskEpoch++
			case "participant":
				original.Binding.ParticipantID = "other-participant"
			case "same-generation-same-turn":
				original.Binding.TurnID = input.Binding.TurnID
				original.Binding.TurnGeneration = input.Binding.TurnGeneration
			case "same-operation":
				original.Binding.OperationID = input.Binding.OperationID
			case "same-generation":
				original.Binding.TurnGeneration = input.Binding.TurnGeneration
			case "older-generation":
				original.Binding.TurnGeneration = input.Binding.TurnGeneration + 1
			}
			account, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(original.Binding))
			a := chatAccountAuthorizationCapture(t, account, original)
			calls := 0
			var refused error
			h := chatAccountAuthorizationPromote(t, f, input, capability.SendAuthorization(func(ctx context.Context, current capability.SendCurrent) error {
				calls++
				refused = a(ctx, current)
				return refused
			}))
			f.physical.account = accountSnapshot()
			chatAccountAuthorizationPrepare(t, f, input.Binding)
			if err := h.Send(context.Background(), 10000); err != nil {
				t.Fatal("known crossed-lineage settlement", err)
			}
			if calls != 1 || !errors.Is(refused, domainapproval.Unavailable) {
				t.Fatal("crossed live Chat callback did not refuse", calls, refused)
			}
			assertRefusedSend(t, f, h, input.Binding, 0)
			if calls != 1 {
				t.Fatal("crossed authorization retried")
			}
		})
	}
}

func TestChatAccountAuthorizationCapturesCallerValuesAndGuardsFacadeFollow(t *testing.T) {
	for _, variant := range []string{"matching", "changed-principal", "revoked", "replaced", "expired", "changed-selection"} {
		t.Run(variant, func(t *testing.T) {
			ctx := context.Background()
			f := newChatFixture(t)
			input := chatAccountAuthorizationInput()
			account, owner, clock := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
			a := chatAccountAuthorizationCapture(t, account, input)
			admitted := input
			// Caller-owned originals can change after capture. The same guard
			// must retain binding, approval ID, grant pointer and requested account.
			input.Binding = turn.TurnBinding{}
			input.Selection.AccountID = strings.Repeat("d", 64)
			account.ApprovalID, account.Grant = "unapproved", nil
			calls := 0
			captured := capability.SendAuthorization(func(ctx context.Context, current capability.SendCurrent) error {
				calls++
				return a(ctx, current)
			})
			h := chatAccountAuthorizationPromote(t, f, admitted, captured)
			f.physical.account = accountSnapshot()
			chatAccountAuthorizationPrepare(t, f, admitted.Binding)
			if err := h.Send(ctx, 10000); err != nil || f.physical.sends != 1 || calls != 1 {
				t.Fatal("caller mutation redirected captured first Send", err, calls, f.physical.sends)
			}
			first := finishTurn(t, h)
			next := admitted
			next.Binding.TurnID, next.Binding.OperationID = "follow-turn", "follow-operation"
			next.Binding.TurnGeneration++
			next.Prompt = "Same conversation follow-up"
			if variant == "changed-selection" {
				next.Selection.AccountID = strings.Repeat("d", 64)
				next.Resolution.Resolved = next.Selection
				follow, err := f.follow(ctx, h, next)
				if follow != nil || !errors.Is(err, domainlifecycle.Code("CHAT_LIFECYCLE_MISMATCH")) || err.Error() != "CHAT_LIFECYCLE_MISMATCH" || calls != 1 || f.physical.sends != 1 {
					t.Fatal("Follow accepted a changed requested account", follow, err)
				}
				return
			}
			follow, err := f.follow(ctx, h, next)
			if err != nil || follow == nil {
				t.Fatal("actual Follow after ACK/settlement", follow, err)
			}
			p := chatAccountAuthorizationPrepare(t, f, next.Binding)
			if p.ConversationID != first.ProviderConversationID || p.Binding.ProfileID != first.Binding.ProfileID || p.Binding.BackendGeneration != first.Binding.BackendGeneration || p.Binding.OwnerID != first.Binding.OwnerID || p.Binding.SessionID != first.Binding.SessionID || p.Binding.TaskID != first.Binding.TaskID || p.Binding.TaskEpoch != first.Binding.TaskEpoch || p.Binding.ParticipantID != first.Binding.ParticipantID || p.Binding.TurnID == first.Binding.TurnID || p.Binding.OperationID == first.Binding.OperationID || p.Binding.TurnGeneration != first.Binding.TurnGeneration+1 {
				t.Fatal("Follow crossed conversation/stable lineage", p, first)
			}
			f.physical.verifyHook = func() {
				switch variant {
				case "changed-principal":
					f.physical.account.PrincipalKey = strings.Repeat("d", 64)
				case "revoked":
					if _, err := owner.Revoke(ctx, 1); err != nil {
						t.Fatal(err)
					}
				case "replaced":
					if _, err := owner.Approve(ctx, "replacement-approval", 1, chatAccountAuthorizationObservation()); err != nil {
						t.Fatal(err)
					}
				case "expired":
					clock.now = 100
				}
			}
			if err := follow.Send(ctx, 10000); err != nil || calls != 2 {
				t.Fatal("Follow dropped original disclosure guard", err, calls)
			}
			if variant == "matching" {
				second := finishTurn(t, follow)
				if f.physical.sends != 2 || second.Binding != next.Binding || second.ProviderConversationID != first.ProviderConversationID {
					t.Fatal("approved Follow did not keep exact conversation", second)
				}
				retained, err := h.Result(ctx)
				if err != nil || retained.Binding != first.Binding || retained.Text != first.Text || retained.ProviderConversationID != second.ProviderConversationID || !retained.Acknowledged || f.physical.sends != 2 {
					t.Fatal("Follow changed historical result or sent again", retained, err)
				}
				return
			}
			assertRefusedSend(t, f, follow, next.Binding, 1)
			if calls != 2 {
				t.Fatal("Follow refusal retried original guard")
			}
		})
	}
}

func TestChatAccountAuthorizationRetainedSendCurrentCannotAuthorizeLaterTurn(t *testing.T) {
	ctx := context.Background()
	f := newChatFixture(t)
	input := chatAccountAuthorizationInput()
	account, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	a := chatAccountAuthorizationCapture(t, account, input)
	var retained capability.SendCurrent
	calls := 0
	h := chatAccountAuthorizationPromote(t, f, input, capability.SendAuthorization(func(ctx context.Context, current capability.SendCurrent) error {
		calls++
		if calls == 1 {
			retained = current
			return a(ctx, current)
		}
		// Deliberately try the retained first-turn capability instead of the
		// newly issued one. The real Chat owner must keep it expired.
		return a(ctx, retained)
	}))
	f.physical.account = accountSnapshot()
	chatAccountAuthorizationPrepare(t, f, input.Binding)
	if err := h.Send(ctx, 10000); err != nil || retained == nil || f.physical.sends != 1 {
		t.Fatal("first private capability", retained, err)
	}
	if err := a(ctx, retained); err == nil || err.Error() != "chat_account_unavailable" {
		t.Fatal("retained capability authorized outside Send", err)
	}
	inspected := false
	if err := retained.WithCurrent(ctx, func(turn.TurnBinding) error { inspected = true; return nil }); err == nil || inspected {
		t.Fatal("expired capability reached live Chat inspection", err)
	}
	if snapshot, err := retained.AccountSnapshot(ctx); err == nil || snapshot != (domainapproval.AccountObservation{}) {
		t.Fatal("expired capability retained live account evidence", snapshot, err)
	}
	finishTurn(t, h)
	next := input
	next.Binding.TurnID, next.Binding.OperationID = "follow-turn", "follow-operation"
	next.Binding.TurnGeneration++
	next.Prompt = "Follow cannot reuse a prior SendCurrent"
	follow, err := f.follow(ctx, h, next)
	if err != nil {
		t.Fatal("actual Follow for stale capability probe", err)
	}
	chatAccountAuthorizationPrepare(t, f, next.Binding)
	if err := follow.Send(ctx, 10000); err != nil || calls != 2 {
		t.Fatal("stale capability known settlement", err, calls)
	}
	assertRefusedSend(t, f, follow, next.Binding, 1)
	if calls != 2 {
		t.Fatal("stale capability retried")
	}
}

func TestChatAccountAuthorizationFollowMayReuseOriginalTurnIDAtNewGeneration(t *testing.T) {
	ctx := context.Background()
	f := newChatFixture(t)
	input := chatAccountAuthorizationInput()
	account, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	a := chatAccountAuthorizationCapture(t, account, input)
	calls := 0
	first := chatAccountAuthorizationPromote(t, f, input, capability.SendAuthorization(func(ctx context.Context, current capability.SendCurrent) error {
		calls++
		return a(ctx, current)
	}))
	f.physical.account = accountSnapshot()
	chatAccountAuthorizationPrepare(t, f, input.Binding)
	if err := first.Send(ctx, 10000); err != nil || f.physical.sends != 1 {
		t.Fatal("first A/gen1/op1 Send", err)
	}
	r1 := finishTurn(t, first)
	secondInput := input
	secondInput.Binding.TurnID, secondInput.Binding.OperationID = "turn-b", "operation-2"
	secondInput.Binding.TurnGeneration++
	secondInput.Prompt = "Second B/gen2/op2 turn"
	second, err := f.follow(ctx, first, secondInput)
	if err != nil || second == nil {
		t.Fatal("second actual Follow", second, err)
	}
	p2 := chatAccountAuthorizationPrepare(t, f, secondInput.Binding)
	if err := second.Send(ctx, 10000); err != nil || f.physical.sends != 2 {
		t.Fatal("second B/gen2/op2 Send", err)
	}
	r2 := finishTurn(t, second)
	thirdInput := input
	// TurnID uniqueness is generation-scoped. A differs from the immediate
	// predecessor B, while the globally consumed OperationID remains fresh.
	thirdInput.Binding.OperationID = "operation-3"
	thirdInput.Binding.TurnGeneration = 3
	thirdInput.Prompt = "Third A/gen3/op3 turn"
	third, err := f.follow(ctx, second, thirdInput)
	if err != nil || third == nil {
		t.Fatal("third actual Follow rejected valid generation-scoped TurnID", third, err)
	}
	p3 := chatAccountAuthorizationPrepare(t, f, thirdInput.Binding)
	if p2.ConversationID != r1.ProviderConversationID || r2.ProviderConversationID != r1.ProviderConversationID || p3.ConversationID != r1.ProviderConversationID {
		t.Fatal("three turns crossed provider conversation", p2, r2, p3)
	}
	if err := third.Send(ctx, 10000); err != nil {
		t.Fatal("third A/gen3/op3 Send settlement", err)
	}
	if f.physical.sends != 3 || calls != 3 {
		refused, err := third.Result(ctx)
		t.Fatalf("valid A/gen3/op3 Follow refused: physical Exchange sends=%d want=3, original-guard calls=%d want=3, result=%+v, result error=%v", f.physical.sends, calls, refused, err)
	}
	r3 := finishTurn(t, third)
	if r3.Binding != thirdInput.Binding || r3.ProviderConversationID != r1.ProviderConversationID {
		t.Fatal("third turn lost stable lineage or conversation", r3)
	}
}

func TestChatAccountAuthorizationReadsTheSnapshotBeforeTheAccountGate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var log, authorized []string
	f := newChatFixtureGate(t, ctx, &orderedGate{name: "chat", log: &log})
	input := chatAccountAuthorizationInput()
	owner, err := approval.New(chatAccountAuthorizationScope(input.Binding), &orderedGate{name: "account", log: &log}, &accountClock{now: 1})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := owner.Approve(ctx, "ordered-approval", 0, chatAccountAuthorizationObservation())
	if err != nil {
		t.Fatal(err)
	}
	a := chatAccountAuthorizationCapture(t, &client.ApprovedAccount{Grant: grant, ApprovalID: "ordered-approval"}, input)
	h := chatAccountAuthorizationPromote(t, f, input, capability.SendAuthorization(func(ctx context.Context, current capability.SendCurrent) error {
		log = nil
		err := a(ctx, current)
		authorized = slices.Clone(log)
		return err
	}))
	f.physical.account = accountSnapshot()
	chatAccountAuthorizationPrepare(t, f, input.Binding)
	if err := h.Send(ctx, 10000); err != nil || f.physical.sends != 1 {
		t.Fatal("ordered Send", err)
	}
	if got := strings.Join(authorized, " "); got != "chat+ chat- account+ chat+ chat- account-" {
		t.Fatal("authorization lock order changed", got)
	}
}

// An approved admission that would leave a Send unchecked is refused before any
// conversation is asked for: neither a missing capture nor an absent guard is read
// as consent.
func TestGuardRefusesAnAdmissionWithoutACaptureOrAGuard(t *testing.T) {
	input := chatAccountAuthorizationInput()
	account, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	refused := errors.New("bind refused")
	for name, c := range map[string]struct {
		consent *scriptedConsent
		model   capability.CapturedModel
		want    error
	}{
		"no capture": {&scriptedConsent{}, nil, errAuthorizationInvalid},
		"no guard":   {&scriptedConsent{mute: true}, "captured", errAuthorizationInvalid},
		"refused":    {&scriptedConsent{bindErr: refused}, "captured", refused},
	} {
		if a, err := guard(c.consent, approved{account: *account, model: c.model}, input.Binding, input.Selection.AccountID); a != nil || err != c.want {
			t.Fatal(name, a, err)
		}
	}
}
