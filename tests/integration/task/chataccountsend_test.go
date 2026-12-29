package task_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	conversation "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

type accountSendClock struct{ now uint64 }

func (c *accountSendClock) NowMillis() uint64 { return c.now }

// The private approval owner cannot be revoked through Computer. For these
// cases the test owns a second Chat grant around the real dispatch guard.
type accountChat struct {
	peer.IntentChat
	control *accountControl
}

type accountOwner struct {
	peer.IntentOwner
	control *accountControl
}

type accountControl struct {
	peer.IntentAccount
	scope    conversation.AccountScope
	owner    *conversation.Account
	grant    *conversation.AccountGrant
	selected string
	clock    accountSendClock
}

func (c accountChat) Admit(ctx context.Context, b intent.Binding, digest string) (peer.IntentOwner, error) {
	owner, err := c.IntentChat.Admit(ctx, b, digest)
	if err != nil {
		return nil, err
	}
	c.control.scope = conversation.AccountScope{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID}
	return accountOwner{owner, c.control}, nil
}

func (o accountOwner) Account(_ peer.IntentClock) (peer.IntentAccount, error) {
	account, err := o.IntentOwner.Account(&o.control.clock)
	if err != nil {
		return nil, err
	}
	o.control.IntentAccount = account
	return o.control, nil
}

type approvedSend struct {
	peer.CurrentTaskAdmission
	control *accountControl
	seen    conversation.AccountSnapshot
}

func (s approvedSend) WithCurrent(ctx context.Context, inspect func(*authority.Binding) error) error {
	c := s.control
	return c.grant.WithCurrent(ctx, c.scope, c.selected, s.seen, func() error {
		return s.CurrentTaskAdmission.WithCurrent(ctx, inspect)
	})
}

func (c *accountControl) Guard(ctx context.Context, send peer.IntentSend) (peer.CurrentTaskAdmission, error) {
	current, err := c.IntentAccount.Guard(ctx, send)
	if err != nil || c.owner == nil {
		return current, err
	}
	seen, err := send.AccountSnapshot(ctx)
	if err != nil || seen == nil || c.grant == nil {
		return nil, errors.New("chat_account_unavailable")
	}
	return approvedSend{current, c, conversation.AccountSnapshot{State: seen.State, Source: seen.Source, PrincipalKey: seen.PrincipalKey, ObservedAtMillis: seen.ObservedAtMillis, ExpiresAtMillis: seen.ExpiresAtMillis}}, nil
}

func accountSendFixture(t *testing.T, variant string) (*chatComputerFixture, *ComputerIngress, intent.Receipt, *accountControl) {
	t.Helper()
	control := &accountControl{selected: "explicit-account-approval", clock: accountSendClock{now: 1}}
	f, computer, a := admitReadIntent(t, func(chat *container.ChatIngress, computer *ComputerIngress) error {
		shared := container.IntentChat(chat.Facade, func(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) (string, conversation.Binding) {
			h := chat.Retain(id, binding, live, beforeSend)
			return h.ID, h.Binding
		})
		return intentsvc.Share(computer.intents, accountChat{shared, control})
	})
	approveReadAccountFixture(t, computer, a)
	resolveReadSelectionFixture(t, computer, a)
	f.physical.account = accountSendSnapshot()
	switch variant {
	case "matching", "missing", "changed", "expired", "computer-revoked":
		return f, computer, a, control
	}
	scope := control.scope
	if variant == "scope" {
		scope.SessionID = "other-session"
	}
	var err error
	control.owner, err = conversation.NewAccount(scope, &gate.Mutex{}, &control.clock)
	if err != nil {
		t.Fatal(err)
	}
	control.grant, err = control.owner.Approve(context.Background(), control.selected, 0, conversation.AccountSnapshot{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 1, ExpiresAtMillis: 100})
	if err != nil {
		t.Fatal(err)
	}
	switch variant {
	case "selected-id":
		control.selected = "unapproved"
	case "missing-grant":
		control.grant = nil
	}
	return f, computer, a, control
}

func accountSendSnapshot() bridge.AccountObservation {
	return bridge.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 1, ExpiresAtMillis: 100}
}

func TestReadIntentKnownNotSentResultSurvivesWireWithoutProviderIDs(t *testing.T) {
	f, computer, admission := readIntentUnapprovedFixture(t)
	approveReadAccountFixture(t, computer, admission)
	resolveReadSelectionFixture(t, computer, admission)
	f.physical.account = accountSendSnapshot()
	peer := chatComputerWireServe(t, f, computer)
	handle, err := computer.promoteRead(context.Background(), "wire-promote", readIntentPromotion(admission))
	if err != nil {
		t.Fatal(err)
	}
	// Known final account mismatch: no physical Send and no provider IDs exist.
	f.physical.verifyHook = func() { f.physical.account.PrincipalKey = strings.Repeat("d", 64) }
	taskWireTestData[wire.Empty](t, progressed(t, peer, "wire-send", handle.HandleId), "Empty")
	before := len(f.journal.entries)
	// Its page was asked for the check, and has no news of a message it never had.
	taskWireTestData[wire.Empty](t, progressed(t, peer, "wire-later", handle.HandleId), "Empty")
	if f.physical.observes != 0 {
		t.Fatal("the page of an unsent turn was looked at")
	}
	body := chatComputerWireJSON(t, wire.ChatHandleRequest{HandleId: handle.HandleId})
	for attempt := range 2 {
		state := taskWireTestData[wire.ChatState](t, peer.call("chat.conversation.state", "", body), "ChatState")
		if state.Handle != *handle || !state.HasResult || state.Phase != "result-ready" || state.DeliveryAcknowledged || state.LifecycleSettled || state.Released || state.FollowReady {
			t.Fatal("known failure state changed", state)
		}
		taskWireTestData[wire.ChatFrames](t, peer.call("chat.conversation.events", "", chatComputerWireJSON(t, wire.ChatEventsRequest{HandleId: handle.HandleId, AfterSequence: "0"})), "ChatFrames")
		result := taskWireTestData[wire.ChatResult](t, peer.call("chat.conversation.result", "", body), "ChatResult")
		if result.Handle != *handle || result.Outcome != "failed" || result.Code != "SEND_NOT_SENT" || result.ConversationId != "" || result.UserTurnId != "" || result.ReplyId != "" || result.Acknowledged || result.Complete || result.Text != "" {
			t.Fatal("known failure result changed", result)
		}
		if attempt == 0 {
			for _, field := range []string{"conversation", "user", "reply"} {
				for _, vector := range []struct {
					value string
					valid bool
				}{
					{"", true}, {strings.Repeat("a", 256), true}, {strings.Repeat("é", 128), true},
					{strings.Repeat("a", 257), false}, {strings.Repeat("é", 129), false}, {"bad\x00id", false}, {"bad\rid", false}, {"bad\nid", false},
				} {
					v := result
					switch field {
					case "conversation":
						v.ConversationId = vector.value
					case "user":
						v.UserTurnId = vector.value
					case "reply":
						v.ReplyId = vector.value
					}
					if (wire.Validate("ChatResult", []byte(chatComputerWireJSON(t, v))) == nil) != vector.valid {
						t.Fatal("provider ID bound changed", field, len(vector.value))
					}
				}
			}
		}
	}
	if f.physical.sends != 0 || len(f.journal.entries) != before {
		t.Fatal("retained observation repeated or settled Send")
	}
}

func TestReadIntentAccountApprovalGuardsFinalDisclosure(t *testing.T) {
	for _, variant := range []string{"matching", "missing", "changed", "revoked", "replaced", "expired", "scope", "selected-id", "missing-grant"} {
		t.Run(variant, func(t *testing.T) {
			f, computer, a, control := accountSendFixture(t, variant)
			ctx := context.Background()
			owner, clock := control.owner, &control.clock
			h, err := computer.promoteRead(ctx, "promote", readIntentPromotion(a))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.ingress.Facade.PrepareNext(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			actual, err := f.ingress.Get(h.HandleId)
			if err != nil {
				t.Fatal(err)
			}
			verified := false
			f.physical.verifyHook = func() {
				verified = true
				switch variant {
				case "missing":
					f.physical.account = bridge.AccountObservation{}
				case "changed":
					f.physical.account.PrincipalKey = strings.Repeat("d", 64)
				case "revoked":
					if _, err := owner.Revoke(ctx, 1); err != nil {
						t.Fatal(err)
					}
				case "replaced":
					if _, err := owner.Approve(ctx, "replacement-approval", 1, conversation.AccountSnapshot{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("c", 64), ObservedAtMillis: 1, ExpiresAtMillis: 100}); err != nil {
						t.Fatal(err)
					}
				case "expired":
					clock.now = 100
				}
			}
			// Bypass the ingress convenience wrapper: the actual Chat handle retains
			// this final authorization, so direct callers cannot omit account checking.
			if err := actual.Conversation.Send(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			if !verified {
				t.Fatal("verification did not run")
			}
			if variant == "matching" {
				if f.physical.sends != 1 {
					t.Fatal("approved dispatch missing")
				}
				return
			}
			if f.physical.sends != 0 {
				t.Fatal("unapproved account disclosed prompt")
			}
			result, err := actual.Conversation.Result(ctx)
			if err != nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
				t.Fatal("known refusal lost", result, err)
			}
			entries := len(f.journal.entries)
			if err := actual.Conversation.Send(ctx, 10000); err == nil || f.physical.sends != 0 || len(f.journal.entries) != entries {
				t.Fatal("refused account dispatch replayed", err)
			}
		})
	}
}

func TestReadIntentAccountApprovalIsRetainedOnExactFollowup(t *testing.T) {
	for _, variant := range []string{"matching", "account-revoked", "computer-revoked"} {
		t.Run(variant, func(t *testing.T) {
			f, computer, a, control := accountSendFixture(t, variant)
			ctx := context.Background()
			owner := control.owner
			h, err := computer.promoteRead(ctx, "promote", readIntentPromotion(a))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = f.ingress.Facade.PrepareNext(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			actual, err := f.ingress.Get(h.HandleId)
			if err != nil {
				t.Fatal(err)
			}
			if err = actual.Conversation.Send(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			for n := 0; n < 2; n++ {
				if err = actual.Conversation.Observe(ctx, 10000); err != nil {
					t.Fatal(err)
				}
			}
			result := f.finish(t, actual)
			next := chatComputerInput(false)
			selected := readIntentPromotion(a)
			next.Selection, next.Resolution = selected.Selection, selected.Resolution
			next.PreviousHandle = &h.HandleId
			follow, err := createTurn(ctx, f.ingress, "followup", next)
			if err != nil {
				t.Fatal(err)
			}
			if follow.Binding.TaskId != a.TaskID || follow.Binding.TurnId == a.TurnID {
				t.Fatal("followup identity lost")
			}
			prepared, err := f.ingress.Facade.PrepareNext(ctx, 10000)
			if err != nil || prepared.ConversationID != result.ConversationID {
				t.Fatal("provider identity lost", err)
			}
			second, err := f.ingress.Get(follow.HandleId)
			if err != nil {
				t.Fatal(err)
			}
			f.physical.verifyHook = func() {
				if variant == "account-revoked" {
					if _, err := owner.Revoke(ctx, 1); err != nil {
						t.Fatal(err)
					}
				}
				if variant == "computer-revoked" {
					if _, err := computer.Deactivate(ctx, "followup-revoked"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err = second.Conversation.Send(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			if variant == "matching" {
				if f.physical.sends != 2 {
					t.Fatal("approved followup lost exact authority")
				}
				return
			}
			if f.physical.sends != 1 {
				t.Fatal("followup dropped captured account authority")
			}
			refused, err := second.Conversation.Result(ctx)
			if err != nil || refused.Code != "SEND_NOT_SENT" {
				t.Fatal("followup refusal missing", refused, err)
			}
		})
	}
}
