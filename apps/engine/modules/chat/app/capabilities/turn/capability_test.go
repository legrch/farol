package turn

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	consentcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
)

// A missing dependency would only show at the first admission, after its operation
// was spent.
func TestNewRefusesAMissingDependency(t *testing.T) {
	whole := newRegistry(t).parts
	for name, drop := range map[string]func(*Deps){
		"conversations": func(d *Deps) { d.Conversations = nil },
		"profile":       func(d *Deps) { d.ProfileID = "" },
		"backend":       func(d *Deps) { d.BackendGeneration = "" },
		"owner":         func(d *Deps) { d.OwnerID = "" },
		"resolver":      func(d *Deps) { d.Resolver = nil },
		"owners":        func(d *Deps) { d.Owners = nil },
		"consent":       func(d *Deps) { d.Consent = nil },
		"clock":         func(d *Deps) { d.Clock = nil },
		"new id":        func(d *Deps) { d.NewID = nil },
		"gate":          func(d *Deps) { d.Gate = nil },
		"pages":         func(d *Deps) { d.Pages = nil },
	} {
		parts := whole
		drop(&parts)
		if s, err := New(parts); s != nil || err != errDependencies {
			t.Fatal(name, s, err)
		}
	}
}

// retained counts the retained turns.
func (r *registry) retained(t *testing.T) int {
	t.Helper()
	r.parts.Gate.Lock()
	defer r.parts.Gate.Unlock()
	return len(r.entries)
}

// spent reports whether operation was claimed. It claims one that was not.
func (r *registry) spent(t *testing.T, operation string) bool {
	t.Helper()
	r.parts.Gate.Lock()
	defer r.parts.Gate.Unlock()
	return errors.Is(r.used.Claim(operation), fence.ErrReused)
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
type standing struct {
	Busy     bool
	Ended    bool
	Unsent   bool
	Released bool
	Unknown  bool
}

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
		return nil, capabilityport.ErrFull
	}
	if p.nextErr != nil && !errors.Is(p.nextErr, clientport.ErrNotHandedOut) {
		return nil, p.nextErr
	}
	return &turn.TurnBinding{TurnID: p.next}, p.nextErr
}

func (*page) Create(context.Context, conversation.Input) (capabilityport.LiveConversation, error) {
	return nil, errStep
}

func (*page) CreateAuthorized(context.Context, capabilityport.CreateAuthorizedParams) (capabilityport.LiveConversation, error) {
	return nil, errStep
}

func (*page) Follow(context.Context, capabilityport.FollowParams) (capabilityport.LiveConversation, error) {
	return nil, errStep
}

// paged is the conversation of one turn over that page.
type paged struct {
	capabilityport.LiveConversation
	page   *page
	handle string
}

func (l paged) Admission() (turn.TurnBinding, bool) { return turn.TurnBinding{TurnID: l.handle}, true }

func (l paged) WithConversation(ctx context.Context, inspect func(conversation.State) error) error {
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
		return capabilityport.ErrBusy
	}
	state := conversation.State{
		HasResult: p.at.Ended,
		Unsent:    p.at.Unsent,
		Released:  p.at.Released,
	}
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

type ticking struct {
	now uint64
}

func (c *ticking) NowMillis() uint64 { c.now += 1000; return c.now }

// sender is one capability whose turns all stand behind turns.
func sender(t *testing.T, turns *page) *Capability {
	t.Helper()
	service := newRegistry(t).Capability
	service.parts.Conversations, service.parts.Clock = turns, &ticking{}
	for _, handle := range []string{"turn", "older", "other", "one", "two", "first", "second"} {
		if err := service.Retain(RetainParams{
			Handle:  handle,
			Binding: turn.TurnBinding{TurnID: handle},
			Live: paged{
				page:   turns,
				handle: handle,
			},
			BeforeSend: nil,
		}); err != nil {
			t.Fatal(err)
		}
	}
	return service
}

func TestACapabilityNeedsItsPagesConversationsAndClock(t *testing.T) {
	whole := newRegistry(t).parts
	for name, drop := range map[string]func(*Deps){
		"pages": func(d *Deps) { d.Pages = nil },
		"turns": func(d *Deps) { d.Conversations = nil },
		"clock": func(d *Deps) { d.Clock = nil },
	} {
		parts := whole
		drop(&parts)
		if owner, err := New(parts); owner != nil || !errors.Is(err, errDependencies) {
			t.Error(name, err)
		}
	}
}

func TestAnUnknownHandleReachesNothing(t *testing.T) {
	r, ctx := newRegistry(t), context.Background()
	for name, call := range map[string]func() error{
		"send":    func() error { return r.sendPage(ctx, "none", 0) },
		"observe": func() error { return r.look(ctx, "none", 0) },
		"result":  func() error { _, err := r.Read(ctx, "none"); return err },
		"events": func() error {
			_, err := r.ReadEvents(ctx, capabilityport.ReadEventsParams{
				Handle: "none",
				After:  0,
			})
			return err
		},
		"state": func() error { _, err := r.State(ctx, "none"); return err },
		"ack": func() error {
			return r.Acknowledge(ctx, capabilityport.AcknowledgeParams{
				Handle:   "none",
				ResultID: "",
			})
		},
		"frame": func() error {
			_, err := r.AcknowledgeFrame(ctx, capabilityport.AcknowledgeFrameParams{
				Handle:   "none",
				Sequence: 0,
			})
			return err
		},
		"retain": func() error {
			return r.Retain(RetainParams{
				Handle:     "none",
				Binding:    turn.TurnBinding{},
				Live:       nil,
				BeforeSend: nil,
			})
		},
	} {
		if err := call(); err != capabilityport.ErrHandleRefused {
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
	if err := r.Retain(RetainParams{
		Handle:     "live",
		Binding:    turn.TurnBinding{},
		Live:       live,
		BeforeSend: before,
	}); err != nil {
		t.Fatal(err)
	}
	r.chats.prepared = &turn.TurnBinding{}
	r.chats.preparing = func() { ran = append(ran, "prepare"); r.free(t, "prepare") }
	send := r.sendPage(ctx, "live", 0)
	observe := r.look(ctx, "live", 0)
	_, read := r.Read(ctx, "live")
	_, events := r.ReadEvents(ctx, capabilityport.ReadEventsParams{
		Handle: "live",
		After:  0,
	})
	_, state := r.State(ctx, "live")
	ack := r.Acknowledge(ctx, capabilityport.AcknowledgeParams{
		Handle:   "live",
		ResultID: "",
	})
	_, frame := r.AcknowledgeFrame(ctx, capabilityport.AcknowledgeFrameParams{
		Handle:   "live",
		Sequence: 0,
	})
	_, _, next := r.next(ctx, 0)
	if err := errors.Join(send, observe, read, events, state, ack, frame, next); err != nil || len(ran) != 9 {
		t.Fatal(err, ran)
	}
}

// unmodelled binds without a model, whose recheck is tested apart from the account
// and the conversation here.
type unmodelled struct {
	capabilityport.ConversationConsent
}

func (u unmodelled) Bind(cmd capabilityport.BindParams) (capabilityport.SendGuard, error) {
	cmd.Model = nil
	return u.ConversationConsent.Bind(cmd)
}

// unissued is a Send capability that no Chat owner stands behind.
type unissued struct{}

func (unissued) AccountSnapshot(context.Context) (approval.AccountObservation, error) {
	return approval.AccountObservation{}, domain.ErrLifecycleInvalid
}

func (unissued) WithCurrent(context.Context, func(turn.TurnBinding) error) error {
	return domain.ErrLifecycleInvalid
}

// refusing is a grant whose owner refuses it before any inspection: one it never
// minted is invalid, and a copy of the one it retains is stale.
type refusing struct {
	refusal error
}

func (r refusing) WithCurrent(context.Context, capabilityport.WithCurrentParams, func(account.Approval) error) error {
	return r.refusal
}

func chatAccountAuthorizationInput() conversation.Input {
	chosen := selection.Selection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountID: strings.Repeat("c", 64),
		ModelID:   "controlled-model",
		Effort:    "low",
		Mode:      "standard",
	}
	return conversation.Input{
		Binding: turn.TurnBinding{
			ProfileID:         "profile",
			BackendGeneration: "backend",
			OwnerID:           "owner",
			SessionID:         "session",
			TaskID:            "task",
			TaskEpoch:         1,
			ParticipantID:     "participant",
			TurnID:            "turn",
			OperationID:       "operation",
			TurnGeneration:    1,
		},
		Required: selection.RequiredControls{
			Model:  true,
			Effort: true,
			Mode:   true,
		},
		Selection: chosen,
		Prompt:    "Controlled useful conversation",
		Resolution: selection.ModelResolution{
			RequestedAlias:    "chatgpt",
			RequestedExecutor: "browser",
			RequestedEffort:   "low",
			RequestedMode:     "standard",
			ConfigSHA256:      strings.Repeat("a", 64),
			TranslationID:     "configured",
			Resolved:          chosen,
		},
	}
}

func chatAccountAuthorizationScope(b turn.TurnBinding) account.Scope {
	return account.Scope{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerID:           b.OwnerID,
		SessionID:         b.SessionID,
	}
}

func chatAccountAuthorizationObservation() approval.AccountObservation {
	s := accountSnapshot()
	return approval.AccountObservation{
		State:            s.State,
		Source:           s.Source,
		PrincipalKey:     s.PrincipalKey,
		ObservedAtMillis: s.ObservedAtMillis,
		ExpiresAtMillis:  s.ExpiresAtMillis,
	}
}

func chatAccountAuthorizationApproval(t *testing.T, scope account.Scope) (*capabilityport.ApprovedAccount, *approvalcap.Capability, *accountClock) {
	t.Helper()
	clock := &accountClock{now: 1}
	owner, err := approvalcap.New(scope, &sync.Mutex{}, clock)
	if err != nil {
		t.Fatal("account approval service", err)
	}
	// This is the explicit owner approval in trusted test setup. A declared
	// account ID and browser observation alone do not mint a private Grant.
	const approvalID = "explicit-account-approval"
	grant, err := owner.Approve(context.Background(), capabilityport.ApproveParams{
		ApprovalID:       approvalID,
		ExpectedRevision: 0,
		Observation:      chatAccountAuthorizationObservation(),
	})
	if err != nil {
		t.Fatal("explicit approval", err)
	}
	return &capabilityport.ApprovedAccount{
		Grant:      grant,
		ApprovalID: approvalID,
	}, owner, clock
}

func chatAccountAuthorizationCapture(t *testing.T, principal *capabilityport.ApprovedAccount, input conversation.Input) capabilityport.SendAuthorization {
	t.Helper()
	a, err := guard(unmodelled{consentcap.New(modelclient.Client{})}, approved{
		account: *principal,
		model:   "captured",
	}, input.Binding, input.Selection.AccountID)
	if err != nil || a == nil {
		t.Fatal("capture authorization", a, err)
	}
	return a
}

func chatAccountAuthorizationPromote(t *testing.T, f *chatFixture, input conversation.Input, a capabilityport.SendAuthorization) capabilityport.LiveConversation {
	t.Helper()
	ctx := context.Background()
	// Capability factory only: this never constructs or executes a Computer read.
	admitted, err := f.service.Admit(ctx, capabilityport.AdmitParams{
		Binding: input.Binding,
		Digest:  strings.Repeat("a", 64),
	})
	if err != nil {
		t.Fatal("private Chat admission", err)
	}
	staged, err := admitted.Stage(ctx, capabilityport.StageParams{
		Input:         input,
		Authorization: a,
	})
	h := staged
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
	named, err := f.service.PrepareNext(ctx, 10000)
	if err != nil || named == nil || *named != binding {
		t.Fatal("prepare exact Chat turn", named, err)
	}
	return preparedTurn{
		Binding:        *named,
		ConversationID: f.physical.prepared,
	}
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
	principal, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	for _, variant := range []string{
		"nil-account", "nil-grant", "empty-approval-id", "invalid-approval-id", "long-approval-id",
		"empty-selected-account", "invalid-selected-account", "long-selected-account",
		"profile", "backend", "owner", "session", "task", "participant", "turn", "operation", "task-epoch", "turn-generation", "invalid-binding-id",
	} {
		t.Run(variant, func(t *testing.T) {
			copied, b, selected := *principal, input.Binding, input.Selection.AccountID
			candidate := &copied
			switch variant {
			case "nil-account":
				copied = capabilityport.ApprovedAccount{}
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
			if a, err := guard(unmodelled{consentcap.New(modelclient.Client{})}, approved{
				account: *candidate,
				model:   "captured",
			}, b, selected); a != nil || err == nil || err.Error() != "chat_account_authorization_invalid" {
				t.Fatal("invalid capture acquired authorization", a, err)
			}
		})
	}
}

// A missing receiver and a consent without a grant are refused by the
// application capability and are pinned beside it.
func TestChatAccountAuthorizationRejectsNilAndUnissuedCurrent(t *testing.T) {
	input := chatAccountAuthorizationInput()
	principal, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	a := chatAccountAuthorizationCapture(t, principal, input)
	for _, test := range []struct {
		name    string
		ctx     context.Context
		current capabilityport.SendCurrent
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
			principal, owner, clock := chatAccountAuthorizationApproval(t, scope)
			switch variant {
			case "unminted-grant":
				principal.Grant = refusing{domain.ErrApprovalInvalid}
			case "copied-grant":
				principal.Grant = refusing{domain.ErrApprovalStale}
			case "selected-approval-id":
				principal.ApprovalID = "unapproved"
			case "selected-account":
				input.Selection.AccountID = strings.Repeat("d", 64)
				input.Resolution.Resolved = input.Selection
			}
			a := chatAccountAuthorizationCapture(t, principal, input)
			calls := 0
			h := chatAccountAuthorizationPromote(t, f, input, capabilityport.SendAuthorization(func(ctx context.Context, current capabilityport.SendCurrent) error {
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
					f.physical.account = approval.AccountObservation{}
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
					if _, err := owner.Approve(context.Background(), capabilityport.ApproveParams{
						ApprovalID:       "replacement-approval",
						ExpectedRevision: 1,
						Observation:      chatAccountAuthorizationObservation(),
					}); err != nil {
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
			principal, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(original.Binding))
			a := chatAccountAuthorizationCapture(t, principal, original)
			calls := 0
			var refused error
			h := chatAccountAuthorizationPromote(t, f, input, capabilityport.SendAuthorization(func(ctx context.Context, current capabilityport.SendCurrent) error {
				calls++
				refused = a(ctx, current)
				return refused
			}))
			f.physical.account = accountSnapshot()
			chatAccountAuthorizationPrepare(t, f, input.Binding)
			if err := h.Send(context.Background(), 10000); err != nil {
				t.Fatal("known crossed-lineage settlement", err)
			}
			if calls != 1 || !errors.Is(refused, domain.ErrApprovalUnavailable) {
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
			principal, owner, clock := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
			a := chatAccountAuthorizationCapture(t, principal, input)
			admitted := input
			// Caller-owned originals can change after capture. The same guard
			// must retain binding, approval ID, grant pointer and requested account.
			input.Binding = turn.TurnBinding{}
			input.Selection.AccountID = strings.Repeat("d", 64)
			principal.ApprovalID, principal.Grant = "unapproved", nil
			calls := 0
			captured := capabilityport.SendAuthorization(func(ctx context.Context, current capabilityport.SendCurrent) error {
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
				if follow != nil || !errors.Is(err, domain.LifecycleCode("CHAT_LIFECYCLE_MISMATCH")) || err.Error() != "CHAT_LIFECYCLE_MISMATCH" || calls != 1 || f.physical.sends != 1 {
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
					if _, err := owner.Approve(ctx, capabilityport.ApproveParams{
						ApprovalID:       "replacement-approval",
						ExpectedRevision: 1,
						Observation:      chatAccountAuthorizationObservation(),
					}); err != nil {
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
	principal, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	a := chatAccountAuthorizationCapture(t, principal, input)
	var retained capabilityport.SendCurrent
	calls := 0
	h := chatAccountAuthorizationPromote(t, f, input, capabilityport.SendAuthorization(func(ctx context.Context, current capabilityport.SendCurrent) error {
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
	if snapshot, err := retained.AccountSnapshot(ctx); err == nil || snapshot != (approval.AccountObservation{}) {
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
	principal, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	a := chatAccountAuthorizationCapture(t, principal, input)
	calls := 0
	first := chatAccountAuthorizationPromote(t, f, input, capabilityport.SendAuthorization(func(ctx context.Context, current capabilityport.SendCurrent) error {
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
	f := newChatFixtureGate(t, ctx, &orderedGate{
		name: "chat",
		log:  &log,
	})
	input := chatAccountAuthorizationInput()
	owner, err := approvalcap.New(chatAccountAuthorizationScope(input.Binding), &orderedGate{
		name: "account",
		log:  &log,
	}, &accountClock{now: 1})
	if err != nil {
		t.Fatal(err)
	}
	grant, err := owner.Approve(ctx, capabilityport.ApproveParams{
		ApprovalID:       "ordered-approval",
		ExpectedRevision: 0,
		Observation:      chatAccountAuthorizationObservation(),
	})
	if err != nil {
		t.Fatal(err)
	}
	a := chatAccountAuthorizationCapture(t, &capabilityport.ApprovedAccount{
		Grant:      grant,
		ApprovalID: "ordered-approval",
	}, input)
	h := chatAccountAuthorizationPromote(t, f, input, capabilityport.SendAuthorization(func(ctx context.Context, current capabilityport.SendCurrent) error {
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
	principal, _, _ := chatAccountAuthorizationApproval(t, chatAccountAuthorizationScope(input.Binding))
	refused := errors.New("bind refused")
	for name, c := range map[string]struct {
		consent *scriptedConsent
		model   capabilityport.CapturedModel
		want    error
	}{
		"no capture": {&scriptedConsent{}, nil, errAuthorizationInvalid},
		"no guard":   {&scriptedConsent{mute: true}, "captured", errAuthorizationInvalid},
		"refused":    {&scriptedConsent{bindErr: refused}, "captured", refused},
	} {
		if a, err := guard(c.consent, approved{
			account: *principal,
			model:   c.model,
		}, input.Binding, input.Selection.AccountID); a != nil || err != c.want {
			t.Fatal(name, a, err)
		}
	}
}
