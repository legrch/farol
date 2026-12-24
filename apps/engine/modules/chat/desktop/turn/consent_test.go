package turn

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/start"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/model"
	"github.com/legrch/farol/transport/desktop"
)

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
				candidate = nil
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
			if a, err := authorization(consent.New(model.Browser{}), candidate, b, selected, nil); a != nil || err == nil || err.Error() != "chat_account_authorization_invalid" {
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
		current *conversation.SendCurrent
		want    string
	}{
		{"nil-context", nil, &conversation.SendCurrent{}, "chat_account_authorization_invalid"},
		{"nil-current", context.Background(), nil, "chat_account_authorization_invalid"},
		{"unissued-current", context.Background(), &conversation.SendCurrent{}, "chat_account_unavailable"},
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
				account.Grant = &approval.Grant{}
			case "copied-grant":
				copied := *account.Grant.(*approval.Grant)
				account.Grant = &copied
			case "selected-approval-id":
				account.ApprovalID = "unapproved"
			case "selected-account":
				input.Selection.AccountID = strings.Repeat("d", 64)
				input.Resolution.Resolved = input.Selection
			}
			a := chatAccountAuthorizationCapture(t, account, input)
			calls := 0
			h := chatAccountAuthorizationPromote(t, f, input, conversation.SendAuthorization(func(ctx context.Context, current *conversation.SendCurrent) error {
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
					if _, err := owner.Revoke(context.Background(), approval.RevokeCommand{ExpectedRevision: 1}); err != nil {
						t.Fatal("revoke private approval", err)
					}
				case "replaced":
					if _, err := owner.Approve(context.Background(), approval.ApproveCommand{ApprovalID: "replacement-approval", ExpectedRevision: 1, Observation: chatAccountAuthorizationObservation()}); err != nil {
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
			h := chatAccountAuthorizationPromote(t, f, input, conversation.SendAuthorization(func(ctx context.Context, current *conversation.SendCurrent) error {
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
			input.Binding = conversation.Binding{}
			input.Selection.AccountID = strings.Repeat("d", 64)
			account.ApprovalID, account.Grant = "unapproved", nil
			calls := 0
			captured := conversation.SendAuthorization(func(ctx context.Context, current *conversation.SendCurrent) error {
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
				follow, err := f.ingress.facade.Follow(ctx, h, next)
				var failure *conversation.Failure
				if follow != nil || !errors.As(err, &failure) || failure.Code != "CHAT_LIFECYCLE_MISMATCH" || failure.Retry != "never" || calls != 1 || f.physical.sends != 1 {
					t.Fatal("Follow accepted a changed requested account", follow, err)
				}
				return
			}
			follow, err := f.ingress.facade.Follow(ctx, h, next)
			if err != nil || follow == nil {
				t.Fatal("actual Facade.Follow after ACK/settlement", follow, err)
			}
			p := chatAccountAuthorizationPrepare(t, f, next.Binding)
			if p.ConversationID != first.ConversationID || p.Binding.ProfileID != first.Binding.ProfileID || p.Binding.BackendGeneration != first.Binding.BackendGeneration || p.Binding.OwnerID != first.Binding.OwnerID || p.Binding.SessionID != first.Binding.SessionID || p.Binding.TaskID != first.Binding.TaskID || p.Binding.TaskEpoch != first.Binding.TaskEpoch || p.Binding.ParticipantID != first.Binding.ParticipantID || p.Binding.TurnID == first.Binding.TurnID || p.Binding.OperationID == first.Binding.OperationID || p.Binding.TurnGeneration != first.Binding.TurnGeneration+1 {
				t.Fatal("Follow crossed conversation/stable lineage", p, first)
			}
			f.physical.verifyHook = func() {
				switch variant {
				case "changed-principal":
					f.physical.account.PrincipalKey = strings.Repeat("d", 64)
				case "revoked":
					if _, err := owner.Revoke(ctx, approval.RevokeCommand{ExpectedRevision: 1}); err != nil {
						t.Fatal(err)
					}
				case "replaced":
					if _, err := owner.Approve(ctx, approval.ApproveCommand{ApprovalID: "replacement-approval", ExpectedRevision: 1, Observation: chatAccountAuthorizationObservation()}); err != nil {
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
				if f.physical.sends != 2 || second.Binding != next.Binding || second.ConversationID != first.ConversationID {
					t.Fatal("approved Follow did not keep exact conversation", second)
				}
				retained, err := h.Result(ctx)
				if err != nil || retained.Binding != first.Binding || retained.Text != first.Text || retained.ConversationID != second.ConversationID || !retained.Acknowledged || f.physical.sends != 2 {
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
	var retained *conversation.SendCurrent
	calls := 0
	h := chatAccountAuthorizationPromote(t, f, input, conversation.SendAuthorization(func(ctx context.Context, current *conversation.SendCurrent) error {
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
	if err := retained.WithCurrent(ctx, func(*conversation.Binding) error { inspected = true; return nil }); err == nil || inspected {
		t.Fatal("expired capability reached live Chat inspection", err)
	}
	if snapshot, err := retained.AccountSnapshot(ctx); err == nil || snapshot != nil {
		t.Fatal("expired capability retained live account evidence", snapshot, err)
	}
	finishTurn(t, h)
	next := input
	next.Binding.TurnID, next.Binding.OperationID = "follow-turn", "follow-operation"
	next.Binding.TurnGeneration++
	next.Prompt = "Follow cannot reuse a prior SendCurrent"
	follow, err := f.ingress.facade.Follow(ctx, h, next)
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
	first := chatAccountAuthorizationPromote(t, f, input, conversation.SendAuthorization(func(ctx context.Context, current *conversation.SendCurrent) error {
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
	second, err := f.ingress.facade.Follow(ctx, first, secondInput)
	if err != nil || second == nil {
		t.Fatal("second actual Facade.Follow", second, err)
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
	third, err := f.ingress.facade.Follow(ctx, second, thirdInput)
	if err != nil || third == nil {
		t.Fatal("third actual Facade.Follow rejected valid generation-scoped TurnID", third, err)
	}
	p3 := chatAccountAuthorizationPrepare(t, f, thirdInput.Binding)
	if p2.ConversationID != r1.ConversationID || r2.ConversationID != r1.ConversationID || p3.ConversationID != r1.ConversationID {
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
	if r3.Binding != thirdInput.Binding || r3.ConversationID != r1.ConversationID {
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
	grant, err := owner.Approve(ctx, approval.ApproveCommand{ApprovalID: "ordered-approval", ExpectedRevision: 0, Observation: chatAccountAuthorizationObservation()})
	if err != nil {
		t.Fatal(err)
	}
	a := chatAccountAuthorizationCapture(t, &client.ApprovedAccount{Grant: grant.Grant, ApprovalID: "ordered-approval"}, input)
	h := chatAccountAuthorizationPromote(t, f, input, conversation.SendAuthorization(func(ctx context.Context, current *conversation.SendCurrent) error {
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

// heldGate is the account gate of a start; it tells whether it is held.
type heldGate struct {
	mu   sync.Mutex
	held bool
}

func (g *heldGate) Lock()   { g.mu.Lock(); g.held = true }
func (g *heldGate) Unlock() { g.held = false; g.mu.Unlock() }

// waitingGate is the Chat gate; waited runs before an acquisition.
type waitingGate struct {
	mu     sync.Mutex
	waited func()
}

func (g *waitingGate) Lock() {
	if g.waited != nil {
		g.waited()
	}
	g.mu.Lock()
}
func (g *waitingGate) Unlock() { g.mu.Unlock() }

// Time spent waiting for the Chat gate counts against freshness: an observation
// that expires there sends nothing. The account owner judges it again after the
// guard too; the model check's own instant is pinned beside the capability.
func TestChatAccountAuthorizationChatGateWaitConsumesFreshness(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	account, chat := &heldGate{}, &waitingGate{}
	f := &chatStartFixture{chatFixture: newChatFixtureGate(t, ctx, chat), clock: &accountClock{now: 1}}
	f.ingress.clock = f.clock
	consents := consent.New(model.Browser{})
	f.ingress.consent = consents
	f.ingress.starts = start.New(start.Dependencies{
		Resolver: selection.Resolver{Digests: intent.SHA256{}},
		Owners:   approval.Owners{Gate: func() owner.Gate { return account }},
		Consent:  consents,
		NewID:    desktop.NewID,
	})
	f.physical.account = accountSnapshot()
	// Only the observation of this dispatch expires at 50; the approval and the
	// captured observation stay valid until 100.
	f.physical.verifyHook = func() { f.physical.account.ExpiresAtMillis = 50 }
	started := f.startOrdinary(t, "gate-wait")
	h := f.prepare(t, started.Handle)
	waits := 0
	chat.waited = func() {
		if account.held {
			waits++
			f.clock.now = 50
		}
	}
	if err := h.Send(ctx, 10000); err != nil {
		t.Fatal("known final refusal did not settle", err)
	}
	chat.waited = nil
	if waits != 1 {
		t.Fatal("the Chat gate was not entered under the account gate exactly once", waits)
	}
	assertRefusedSend(t, f.chatFixture, h.Conversation, h.Binding, 0)
}

// refusingModels is the real model policy until it is told to refuse.
type refusingModels struct {
	calls  int
	refuse bool
}

func (m *refusingModels) Correlate(capture client.ModelSelectionCapture, approved client.AccountApproval, observed domainapproval.AccountObservation, now uint64) (client.BrowserModel, error) {
	m.calls++
	if m.refuse {
		return nil, errors.New("controlled model refusal")
	}
	return model.Browser{}.Correlate(capture, approved, observed, now)
}

// The adapter hands the captured model to the guard, and a follow-up turn keeps
// that guard.
func TestChatStartSendRechecksTheCapturedModelOnEveryTurn(t *testing.T) {
	for turn, sends := range map[string]int{"first": 0, "follow": 1} {
		t.Run(turn, func(t *testing.T) {
			f := newChatStartFixture(t)
			models := &refusingModels{}
			consents := consent.New(models)
			f.ingress.consent = consents
			f.ingress.starts = start.New(start.Dependencies{Resolver: selection.Resolver{Digests: intent.SHA256{}}, Owners: approval.Owners{Gate: func() owner.Gate { return gate.New() }}, Consent: consents, NewID: desktop.NewID})
			started := f.startOrdinary(t, "recheck-start")
			target := started.Handle
			if turn == "follow" {
				first := f.prepare(t, target)
				if err := first.Send(context.Background(), 10000); err != nil {
					t.Fatal(err)
				}
				finishTurn(t, first.Conversation)
				target = f.follow(t, started, "recheck-follow")
			}
			h := f.prepare(t, target)
			calls := models.calls
			models.refuse = true
			if err := h.Send(context.Background(), 10000); err != nil || models.calls != calls+1 {
				t.Fatal("Send skipped the captured model", err, models.calls)
			}
			assertRefusedSend(t, f.chatFixture, h.Conversation, h.Binding, sends)
		})
	}
}

func TestChatStartConversationsDoNotShareACapture(t *testing.T) {
	f := newChatStartFixture(t)
	first := f.owned(t, f.startOrdinary(t, "first-conversation").Handle)
	second := f.owned(t, f.startOrdinary(t, "second-conversation").Handle)
	if first.model == nil || second.model == nil || first.model == second.model || first.account == second.account {
		t.Fatal("two conversations share a capture or an account owner")
	}
}
