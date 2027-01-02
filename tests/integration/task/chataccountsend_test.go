package task_test

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/tests/support/readintent"
	"github.com/legrch/farol/tests/support/taskfixture"
)

// accountControl gives the account of the real preview the test's clock: its
// approval ends when the test says so. What else ends one is private to the
// adapter and is tested beside it.
type accountControl struct {
	clock readintent.Clock
}

type accountChat struct {
	peerport.IntentChat
	control *accountControl
}

type accountOwner struct {
	peerport.IntentOwner
	control *accountControl
}

func (c accountChat) Admit(ctx context.Context, params peerport.AdmitParams) (peerport.IntentOwner, error) {
	b := params.Binding
	digest := params.Digest

	owner, err := c.IntentChat.Admit(ctx, peerport.AdmitParams{
		Binding: b,
		Digest:  digest,
	})
	if err != nil {
		return nil, err
	}
	return accountOwner{owner, c.control}, nil
}

func (o accountOwner) Account(_ peerport.IntentClock) (peerport.IntentAccount, error) {
	return o.IntentOwner.Account(&o.control.clock)
}

func accountSendFixture(t *testing.T) (*chatComputerFixture, *ComputerIngress, intent.Receipt, *accountControl) {
	t.Helper()
	control := &accountControl{clock: readintent.Clock{Now: 1}}
	f, computer, a := admitReadIntent(t, func(chat *container.ChatIngress, computer *ComputerIngress) error {
		// No check ahead of the Send: the conversation's own guard is what refuses.
		shared := container.IntentChat(chat.Facade, func(ctx context.Context, id string, binding conversationpeer.Binding, live *conversationpeer.Handle, _ func(context.Context) error) error {
			return chat.Retain(ctx, id, binding, live, nil)
		})
		return intentsvc.Share(computer.intents, accountChat{shared, control}, computer.ownChatHost(), computer.publicationIdentity())
	})
	approveReadAccountFixture(t, computer, a)
	resolveReadSelectionFixture(t, computer, a)
	f.physical.account = readintent.Snapshot()
	return f, computer, a, control
}

func TestReadIntentKnownNotSentResultSurvivesWireWithoutProviderIDs(t *testing.T) {
	f, computer, admission := readIntentUnapprovedFixture(t)
	approveReadAccountFixture(t, computer, admission)
	resolveReadSelectionFixture(t, computer, admission)
	f.physical.account = readintent.Snapshot()
	other := chatComputerWireServe(t, f, computer)
	handle, err := computer.promoteRead(context.Background(), "wire-promote", readIntentPromotion(admission))
	if err != nil {
		t.Fatal(err)
	}
	// Known final account mismatch: no physical Send and no provider IDs exist.
	f.physical.verifyHook = func() { f.physical.account.PrincipalKey = strings.Repeat("d", 64) }
	taskfixture.TaskWireTestData[wire.Empty](t, progressed(t, other, "wire-send", handle.HandleId), "Empty")
	before := len(f.records.entries)
	// Its page was asked for the check, and has no news of a message it never had.
	taskfixture.TaskWireTestData[wire.Empty](t, progressed(t, other, "wire-later", handle.HandleId), "Empty")
	if f.physical.observes != 0 {
		t.Fatal("the page of an unsent turn was looked at")
	}
	body := chatComputerWireJSON(t, wire.ChatHandleRequest{HandleId: handle.HandleId})
	for attempt := range 2 {
		state := taskfixture.TaskWireTestData[wire.ChatState](t, other.Call("chat.conversation.state", "", body), "ChatState")
		if state.Handle != *handle || !state.HasResult || state.Phase != "result-ready" || state.DeliveryAcknowledged || state.LifecycleSettled || state.Released || state.FollowReady {
			t.Fatal("known failure state changed", state)
		}
		taskfixture.TaskWireTestData[wire.ChatFrames](t, other.Call("chat.conversation.events", "", chatComputerWireJSON(t, wire.ChatEventsRequest{
			HandleId:      handle.HandleId,
			AfterSequence: "0",
		})), "ChatFrames")
		result := taskfixture.TaskWireTestData[wire.ChatResult](t, other.Call("chat.conversation.result", "", body), "ChatResult")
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
	if f.physical.sends != 0 || len(f.records.entries) != before {
		t.Fatal("retained observation repeated or settled Send")
	}
}

func TestReadIntentAccountApprovalGuardsFinalDisclosure(t *testing.T) {
	for _, variant := range []string{"matching", "missing", "changed", "expired"} {
		t.Run(variant, func(t *testing.T) {
			f, computer, a, control := accountSendFixture(t)
			ctx := context.Background()
			h, err := computer.promoteRead(ctx, "promote", readIntentPromotion(a))
			if err != nil {
				t.Fatal(err)
			}
			f.prepare(t, h.HandleId)
			actual := heldTurn{h.HandleId, f.ingress}
			verified := false
			f.physical.verifyHook = func() {
				verified = true
				switch variant {
				case "missing":
					f.physical.account = approval.AccountObservation{}
				case "changed":
					f.physical.account.PrincipalKey = strings.Repeat("d", 64)
				case "expired":
					control.clock.Now = 100
				}
			}
			// The turn was retained without a check: the actual Chat handle keeps this
			// final authorization, so no caller can omit account checking.
			if err := actual.Send(ctx); err != nil {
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
			result, err := actual.Result(ctx)
			if err != nil || result.Code != "SEND_NOT_SENT" || result.Outcome != "failed" {
				t.Fatal("known refusal lost", result, err)
			}
			entries := len(f.records.entries)
			// A repeat answers the first Send and asks nothing.
			if err := actual.Send(ctx); err != nil || f.physical.sends != 0 || len(f.records.entries) != entries {
				t.Fatal("refused account dispatch replayed", err)
			}
		})
	}
}

func TestReadIntentAccountApprovalIsRetainedOnExactFollowup(t *testing.T) {
	for _, variant := range []string{"matching", "account-expired", "computer-revoked"} {
		t.Run(variant, func(t *testing.T) {
			f, computer, a, control := accountSendFixture(t)
			ctx := context.Background()
			h, err := computer.promoteRead(ctx, "promote", readIntentPromotion(a))
			if err != nil {
				t.Fatal(err)
			}
			f.prepare(t, h.HandleId)
			actual := heldTurn{h.HandleId, f.ingress}
			if err = actual.Send(ctx); err != nil {
				t.Fatal(err)
			}
			for n := 0; n < 2; n++ {
				if err = actual.Observe(ctx, 10000); err != nil {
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
			f.prepare(t, follow.HandleId)
			second := heldTurn{follow.HandleId, f.ingress}
			if state, err := second.State(ctx); err != nil || state.ProviderConversationID != result.ProviderConversationID {
				t.Fatal("provider identity lost", state, err)
			}
			f.physical.verifyHook = func() {
				if variant == "account-expired" {
					control.clock.Now = 100
				}
				if variant == "computer-revoked" {
					if _, err := computer.Deactivate(ctx, "followup-revoked"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err = second.Send(ctx); err != nil {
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
			refused, err := second.Result(ctx)
			if err != nil || refused.Code != "SEND_NOT_SENT" {
				t.Fatal("followup refusal missing", refused, err)
			}
		})
	}
}
