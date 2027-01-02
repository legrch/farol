package task_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"

	"github.com/legrch/farol/apps/engine/boot/container"
	lifecyclecap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/lifecycle"
	selectioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	chatdomain "github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/inbound/peers/conversation"
	turnrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/turn"
	claimcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/claim"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	computerdomain "github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/tests/support/mapping"
	"github.com/legrch/farol/tests/support/readintent"
)

// Real app/facade/ingress composition with injected Computer, persistence and
// physical browser ports. This is neither native storage nor a live provider.
func readIntentUnapprovedFixture(t *testing.T) (*chatComputerFixture, *ComputerIngress, intent.Receipt) {
	t.Helper()
	return admitReadIntent(t, shareChat)
}

func admitReadIntent(t *testing.T, install func(*container.ChatIngress, *ComputerIngress) error) (*chatComputerFixture, *ComputerIngress, intent.Receipt) {
	t.Helper()
	f := newChatComputerFixture(t)
	computer, _, native, _ := f.computer(t)
	if err := install(f.ingress, computer); err != nil {
		t.Fatal(err)
	}
	a, err := computer.Admit(context.Background(), "original-read-admission", readIntentAdmission{
		Publication:  computer.receipt(),
		SessionId:    "session",
		TaskId:       "original-read-task",
		TurnId:       "original-read-turn",
		WorkspaceIds: []string{"work"},
	})
	if err != nil || a == nil {
		t.Fatal("read admission", a, err)
	}
	fetched := computerInvoke(t, computer.Methods()["computer.workspace.read"], wire.ComputerReadRequest{
		OwnerId:       a.OwnerID,
		SessionId:     a.SessionID,
		TaskId:        a.TaskID,
		TaskEpoch:     a.TaskEpoch,
		ParticipantId: a.ParticipantID,
		TurnId:        a.TurnID,
		Generation:    a.Generation,
		CallId:        "selected-file-read",
		WorkspaceId:   "work",
		RelativePath:  "note.md",
	})
	if fetched.Status != "ok" || native.calls != 1 || f.physical.sends != 0 {
		t.Fatal("captured read", fetched, native.calls)
	}
	return f, computer, *a
}

func readIntentFixture(t *testing.T) (*chatComputerFixture, *ComputerIngress, intent.Receipt) {
	t.Helper()
	f, computer, a := readIntentUnapprovedFixture(t)
	approveReadAccountFixture(t, computer, a)
	resolveReadSelectionFixture(t, computer, a)
	f.physical.account = readintent.Snapshot()
	return f, computer, a
}

// unguardedReadIntentFixture retains the promoted turn without the check ahead
// of a Send, so that the conversation's own guard is what refuses.
func unguardedReadIntentFixture(t *testing.T) (*chatComputerFixture, *ComputerIngress, intent.Receipt) {
	t.Helper()
	f, computer, a := admitReadIntent(t, func(chat *container.ChatIngress, computer *ComputerIngress) error {
		return intentsvc.Share(computer.intents, container.IntentChat(chat.Facade, func(ctx context.Context, id string, binding conversationpeer.Binding, live *conversationpeer.Handle, _ func(context.Context) error) error {
			return chat.Retain(ctx, id, binding, live, nil)
		}), computer.ownChatHost(), computer.publicationIdentity())
	})
	approveReadAccountFixture(t, computer, a)
	resolveReadSelectionFixture(t, computer, a)
	f.physical.account = readintent.Snapshot()
	return f, computer, a
}

func readIntentPromotion(a intent.Receipt) readPromotion {
	in := chatComputerInput(false)
	in.Selection.AccountId = strings.Repeat("c", 64)
	in.Resolution.Resolved = in.Selection
	in.Resolution.ConfigSHA256 = "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e"
	return readPromotion{
		Admission:  a,
		Selection:  in.Selection,
		Resolution: in.Resolution,
		Required:   in.Required,
		Prompt:     "Explain the selected text: test",
	}
}

func TestReadIntentSameOwnerPromotionAndFollow(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	ctx := context.Background()
	in := readIntentPromotion(a)
	h, err := computer.promoteRead(ctx, "explicit-send", in)
	if err != nil || h == nil {
		t.Fatal("promote", h, err)
	}
	if h.Binding.TaskId != a.TaskID || h.Binding.TurnId != a.TurnID || h.Binding.OperationId != a.OperationID || h.Binding.ParticipantId != a.ParticipantID || f.count("admit") != 1 || f.physical.sends != 0 {
		t.Fatal("promotion replaced owner or sent", h)
	}
	entries := len(f.records.entries)
	claims := operationClaims(computer)
	exactAgain, err := computer.promoteRead(ctx, "explicit-send", in)
	if err != nil || !reflect.DeepEqual(h, exactAgain) || len(f.records.entries) != entries || operationClaims(computer) != claims {
		t.Fatal("same-command known replay changed ownership", exactAgain, err)
	}
	again, err := computer.promoteRead(ctx, "duplicate-ui-command", in)
	if err != nil || !reflect.DeepEqual(h, again) || len(f.records.entries) != entries || operationClaims(computer) != claims {
		t.Fatal("known replay created another owner or write", again, err)
	}
	f.prepare(t, h.HandleId)
	actual := heldTurn{h.HandleId, f.ingress}
	if err := actual.Send(ctx); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err := actual.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	frames, err := actual.Events(ctx)
	if err != nil {
		t.Fatal(err)
	}
	useful := false
	for _, frame := range frames {
		if strings.Contains(string(frame.Data), "response.completed") {
			t.Fatal("terminal before useful output")
		}
		useful = useful || strings.Contains(string(frame.Data), "response.output_text.delta")
	}
	if !useful {
		t.Fatal("no useful incremental output")
	}
	result := f.finish(t, actual)
	retained, err := actual.Result(ctx)
	if err != nil || retained.Text != result.Text || f.physical.sends != 1 {
		t.Fatal("retained result replay", retained, err)
	}
	next := chatComputerInput(false)
	next.Selection, next.Resolution = in.Selection, in.Resolution
	next.PreviousHandle = &h.HandleId
	follow, err := createTurn(ctx, f.ingress, "next-turn", next)
	if err != nil || follow.Binding.TaskId != a.TaskID || follow.Binding.ParticipantId != a.ParticipantID || follow.Binding.TurnId == a.TurnID || follow.Binding.OperationId == a.OperationID {
		t.Fatal("same conversation follow", follow, err)
	}
	f.prepare(t, follow.HandleId)
	second := heldTurn{follow.HandleId, f.ingress}
	if state, err := second.State(ctx); err != nil || state.ProviderConversationID != result.ProviderConversationID {
		t.Fatal("follow-up changed provider conversation", state, err)
	}
	if err := second.Send(ctx); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err := second.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	secondResult := f.finish(t, second)
	if secondResult.ProviderConversationID != result.ProviderConversationID || f.physical.sends != 2 {
		t.Fatal("follow-up result lost identity or duplicated Send", secondResult)
	}
}

func TestReadIntentRechecksAuthorityAfterQueueBeforeSend(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	ctx := context.Background()
	h, err := computer.promoteRead(ctx, "promote-before-revoke", readIntentPromotion(a))
	if err != nil {
		t.Fatal(err)
	}
	f.prepare(t, h.HandleId)
	if _, err := computer.Deactivate(ctx, "revoke-after-queue"); err != nil {
		t.Fatal(err)
	}
	actual := heldTurn{h.HandleId, f.ingress}
	before := len(f.records.entries)
	if err := actual.Send(ctx); err == nil || f.physical.sends != 0 || len(f.records.entries) != before {
		t.Fatal("revoked queued intent reached Send", err)
	}
}

func TestReadIntentExplicitWithdrawalClosesCapturedAdmission(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	ctx := context.Background()
	r, err := computer.withdrawRead(ctx, "explicit-discard", readWithdrawal{Admission: a})
	if err != nil || r == nil || r.Admission != a || f.physical.sends != 0 || f.count("cancel") != 1 || f.count("acknowledge") != 1 {
		t.Fatal("withdraw", r, err)
	}
	claims, entries := operationClaims(computer), len(f.records.entries)
	for _, command := range []string{"explicit-discard", "duplicate-discard"} {
		v, err := computer.withdrawRead(ctx, command, readWithdrawal{Admission: a})
		if err != nil || v == nil || *v != *r || operationClaims(computer) != claims || len(f.records.entries) != entries {
			t.Fatal("known withdrawal replay mutated claims or owner", v, err)
		}
	}
	if h, err := computer.promoteRead(ctx, "late-send", readIntentPromotion(a)); err == nil || h != nil || f.physical.sends != 0 {
		t.Fatal("withdrawn preview promoted", h, err)
	}
}

// A late promotion of a withdrawn preview is a known local refusal: it claims
// nothing, reaches no owner and leaves the root usable.
func TestReadIntentLatePromotionPreservesKnownWithdrawal(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	ctx := context.Background()
	command := readWithdrawal{Admission: a}
	first, err := computer.withdrawRead(ctx, "original-discard", command)
	if err != nil || first == nil {
		t.Fatal("withdraw", first, err)
	}
	claims, entries := operationClaims(computer), len(f.records.entries)
	handle, promoteErr := computer.promoteRead(ctx, "late-send", readIntentPromotion(a))
	if handle != nil || promoteErr == nil || operationClaims(computer) != claims || len(f.records.entries) != entries || f.physical.sends != 0 {
		t.Fatal("late promotion had an effect", handle, promoteErr, operationClaims(computer)-claims, len(f.records.entries)-entries, f.physical.sends)
	}
	outcome, err := readAccountOutcome(promoteErr)
	if err != nil || outcome == nil || outcome.Status != "refused" || outcome.Code != "read_intent_withdrawn" {
		t.Fatal("late promotion is not a known refusal", outcome, err)
	}
	replay, err := computer.withdrawRead(ctx, "observe-discard", command)
	if err != nil || replay == nil || *replay != *first {
		t.Fatal("late promotion lost the known withdrawal", replay, err)
	}
	if err := computer.claim("unrelated-operation"); err != nil {
		t.Fatal("late promotion closed the root", err)
	}
}

// Withdrawal needs no reserved slot: with 10,000 settled claims present the
// real read-intent withdrawal, a repeated one and a Deactivate all work.
func TestReadIntentWithdrawalWorksWithManySettledClaims(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	ctx := context.Background()
	for i := range 10000 {
		if err := computer.claim(fmt.Sprint("settled-", i)); err != nil {
			t.Fatal("claim refused", i, err)
		}
	}
	r, err := computer.withdrawRead(ctx, "withdraw-with-many", readWithdrawal{Admission: a})
	if err != nil || r == nil || r.Admission != a || f.physical.sends != 0 || f.count("cancel") != 1 || f.count("acknowledge") != 1 {
		t.Fatal("withdrawal refused with settled claims present", r, err)
	}
	if v, err := computer.withdrawRead(ctx, "withdraw-again", readWithdrawal{Admission: a}); err != nil || v == nil || *v != *r {
		t.Fatal("known withdrawal replay refused", v, err)
	}
	if got, err := computer.Deactivate(ctx, "deactivate-with-many"); err != nil || got == nil {
		t.Fatal("Deactivate refused with settled claims present", got, err)
	}
}

func TestReadIntentRevokedDuringVerifyNeverPhysicallySends(t *testing.T) {
	for _, raw := range []bool{false, true} {
		t.Run(map[bool]string{
			false: "ingress",
			true:  "direct-handle",
		}[raw], func(t *testing.T) {
			fixture := readIntentFixture
			if raw {
				fixture = unguardedReadIntentFixture
			}
			f, computer, a := fixture(t)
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
				if _, err := computer.Deactivate(ctx, "revoke-during-verification"); err != nil {
					t.Fatal(err)
				}
			}
			err = actual.Send(ctx)
			if err != nil || !verified || f.physical.sends != 0 || f.count("dispatch") != 1 || f.count("send-settled") != 1 {
				t.Fatal("revoked disclosure sent or failed to settle", err, verified, f.physical.sends)
			}
			result, err := actual.Result(ctx)
			if err != nil || result.Outcome != "failed" || result.Code != "SEND_NOT_SENT" || result.Text != "" || result.Complete {
				t.Fatal("known not-sent result not retained", result, err)
			}
			before := len(f.records.entries)
			// A repeat answers the first Send and asks nothing.
			if err := actual.Send(ctx); err != nil || f.physical.sends != 0 || len(f.records.entries) != before {
				t.Fatal("refused disclosure retried", err)
			}
			retained, err := actual.Result(ctx)
			if err != nil || !reflect.DeepEqual(retained, result) {
				t.Fatal("retained refusal changed", retained, err)
			}
		})
	}
}

func TestReadIntentCrossedReceiptCannotSelectActualOwner(t *testing.T) {
	for _, field := range []string{"OwnerID", "SessionID", "TaskID", "TaskEpoch", "ParticipantID", "TurnID", "Generation", "OperationID", "StoreRevision"} {
		t.Run(field, func(t *testing.T) {
			f, computer, a := readIntentFixture(t)
			v := reflect.ValueOf(&a).Elem().FieldByName(field)
			if field == "TaskEpoch" || field == "Generation" || field == "StoreRevision" {
				v.SetString("99")
			} else {
				v.SetString("crossed")
			}
			before := len(f.records.entries)
			if h, err := computer.promoteRead(context.Background(), "crossed", readIntentPromotion(a)); err == nil || h != nil || len(f.records.entries) != before || f.physical.sends != 0 {
				t.Fatal("crossed owner accepted", h, err)
			}
		})
	}
}

func TestReadIntentHandleCollisionLeavesThePromotionStaged(t *testing.T) {
	ctx := context.Background()
	var occupied string
	f, computer, a := admitReadIntent(t, func(chat *container.ChatIngress, computer *ComputerIngress) error {
		shared := container.IntentChat(chat.Facade, func(ctx context.Context, _ string, binding conversationpeer.Binding, live *conversationpeer.Handle, beforeSend func(context.Context) error) error {
			return chat.Retain(ctx, occupied, binding, live, beforeSend)
		})
		return intentsvc.Share(computer.intents, shared, computer.ownChatHost(), computer.publicationIdentity())
	})
	approveReadAccountFixture(t, computer, a)
	resolveReadSelectionFixture(t, computer, a)
	f.physical.account = readintent.Snapshot()
	earlier, err := createTurn(ctx, f.ingress, "earlier", chatComputerInput(false))
	if err != nil {
		t.Fatal(err)
	}
	occupied = earlier.HandleId
	original, err := heldTurn{occupied, f.ingress}.State(ctx)
	if err != nil || readIntentPrepared(t, f) != original.Binding.OperationID {
		t.Fatal(original, err)
	}
	prepares := f.physical.prepares
	in := readIntentPromotion(a)
	h, err := computer.promoteRead(ctx, "promote", in)
	if h != nil || readIntentClass(h, err) != "unknown read_intent_promotion_unconfirmed" || !computer.rootState().Unknown() {
		t.Error("collision published a promotion", h, err)
	}
	if got, err := (heldTurn{occupied, f.ingress}).State(ctx); err != nil || got.Binding != original.Binding {
		t.Fatal("original turn replaced", got, err)
	}
	if f.count("promote-conversation") != 0 {
		t.Error("unregistered turn queued")
	}
	readIntentNothingQueued(t, f)
	if f.physical.prepares != prepares || f.physical.sends != 0 {
		t.Fatal("unregistered turn reached a page")
	}
	writes := len(f.records.entries)
	if again, err := computer.promoteRead(ctx, "replacement", in); again != nil || readIntentClass(again, err) != "unknown read_intent_unavailable" || len(f.records.entries) != writes {
		t.Fatal("unconfirmed promotion replayed", again, err)
	}
}

func TestReadIntentUnknownPromotionCannotDispatchOrWithdraw(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	f.records.fail = "promote-conversation"
	h, err := computer.promoteRead(context.Background(), "lost-reply", readIntentPromotion(a))
	if err == nil || h != nil {
		t.Fatal("uncertain promotion accepted", h, err)
	}
	if out, mapped := readAccountOutcome(err); mapped == nil {
		t.Fatal("uncertain promotion became known", out)
	}
	// The Computer root itself is fenced, not only the Chat owner.
	claims := operationClaims(computer)
	if computer.claim("unrelated-operation") == nil || operationClaims(computer) != claims {
		t.Fatal("uncertain promotion left the root open")
	}
	before := len(f.records.entries)
	f.records.fail = ""
	if h, err := computer.promoteRead(context.Background(), "replacement", readIntentPromotion(a)); err == nil || h != nil {
		t.Fatal("unknown promotion retried")
	}
	if r, err := computer.withdrawRead(context.Background(), "cleanup", readWithdrawal{Admission: a}); err == nil || r != nil || len(f.records.entries) != before || f.physical.sends != 0 {
		t.Fatal("unknown owner replayed or cleaned", r, err)
	}
}

func TestReadIntentWithdrawnAuthorityPreventsPromotion(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	if _, err := computer.Deactivate(context.Background(), "settings-change"); err != nil {
		t.Fatal(err)
	}
	before := len(f.records.entries)
	if h, err := computer.promoteRead(context.Background(), "stale-preview-send", readIntentPromotion(a)); err == nil || h != nil || len(f.records.entries) != before || f.physical.sends != 0 {
		t.Fatal("stale preview promoted", h, err)
	}
	// Revocation does not silently discard the user's intent. Its actual owner
	// can still be explicitly withdrawn without another admission or Send.
	if _, err := computer.withdrawRead(context.Background(), "discard-stale-preview", readWithdrawal{Admission: a}); err != nil {
		t.Fatal(err)
	}
}

func readChatStateFixture(t *testing.T, s *container.ChatIngress, h wire.ChatHandle) wire.ChatState {
	t.Helper()
	raw, err := json.Marshal(wire.ChatHandleRequest{HandleId: h.HandleId})
	if err != nil {
		t.Fatal(err)
	}
	out, err := chatMethods(t, s)["chat.conversation.state"].Handle(context.Background(), envelope.Request{
		RequestID: "state-read",
		Body:      raw,
	})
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

func TestChatStateProjectsReleasedOriginalAndLatestSuccessor(t *testing.T) {
	f, s, a := readIntentFixture(t)
	ctx := context.Background()
	promote := readIntentPromotion(a)
	h, err := s.promoteRead(ctx, "promote", promote)
	if err != nil {
		t.Fatal(err)
	}
	initial := readChatStateFixture(t, f.ingress, *h)
	if initial.HasResult || initial.FollowReady || initial.Released || initial.DeliveryAcknowledged || initial.LifecycleSettled {
		t.Fatal(initial)
	}
	f.prepare(t, h.HandleId)
	owned := heldTurn{h.HandleId, f.ingress}
	if err = owned.Send(ctx); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err = owned.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	if readChatStateFixture(t, f.ingress, *h).HasResult {
		t.Fatal("delta mistaken for terminal result")
	}
	result := f.finish(t, owned)
	writes, sends := len(f.records.entries), f.physical.sends
	for n := 0; n < 3; n++ {
		observed := readChatStateFixture(t, f.ingress, *h)
		if !observed.HasResult || !observed.DeliveryAcknowledged || !observed.LifecycleSettled || !observed.Released || !observed.FollowReady || observed.ConversationId != result.ProviderConversationID {
			t.Fatal(observed)
		}
	}
	if len(f.records.entries) != writes || f.physical.sends != sends {
		t.Fatal("state read had effects")
	}
	next := chatComputerInput(false)
	next.Selection, next.Resolution = promote.Selection, promote.Resolution
	next.PreviousHandle = &h.HandleId
	successor, err := createTurn(ctx, f.ingress, "follow", next)
	if err != nil {
		t.Fatal(err)
	}
	old := readChatStateFixture(t, f.ingress, *h)
	latest := readChatStateFixture(t, f.ingress, *successor)
	if old.FollowReady || !old.Released || latest.HasResult || latest.FollowReady || successor.Binding.TaskId != h.Binding.TaskId {
		t.Fatal(old, latest)
	}
}

func TestChatStateRefusesAnEffectEnvelopeOrUnknownHandle(t *testing.T) {
	f, s, a := readIntentFixture(t)
	h, err := s.promoteRead(context.Background(), "promote", readIntentPromotion(a))
	if err != nil {
		t.Fatal(err)
	}
	method, ok := chatMethods(t, f.ingress)["chat.conversation.state"]
	if !ok || method.Handle == nil || method.Concurrent || method.AfterReply != nil {
		t.Fatal("expected a serialized state read without a delivery callback")
	}
	valid := chatComputerWireJSON(t, wire.ChatHandleRequest{HandleId: h.HandleId})
	before := readChatStateFixture(t, f.ingress, *h)
	writes := len(f.records.entries)
	for _, tc := range []struct {
		name      string
		operation string
		body      string
	}{
		{"effect", "unwanted-effect", valid},
		{"unowned", "", `{"handleId":"unowned"}`},
		{"duplicate", "", `{"handleId":"unowned",` + valid[1:]},
		{"extra", "", `{"prompt":"unexpected",` + valid[1:]},
		{"trailing", "", valid + ` {}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := method.Handle(context.Background(), envelope.Request{
				RequestID:   "read",
				OperationID: tc.operation,
				Body:        []byte(tc.body),
			})
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 {
				t.Fatal("expected an empty invalid-request refusal", out, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := method.Handle(ctx, envelope.Request{
		RequestID: "cancelled",
		Body:      []byte(valid),
	})
	if out != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("expected a cancelled read without a state payload", out, err)
	}
	if after := readChatStateFixture(t, f.ingress, *h); after != before || len(f.records.entries) != writes || f.physical.sends != 0 {
		t.Fatal("invalid or cancelled state request mutated the conversation")
	}
}

// readIntentClass renders an outcome as a caller sees it: a known refusal, an
// unknown outcome with its error string, or success.
func readIntentClass(_ any, err error) string {
	outcome, mapped := readAccountOutcome(err)
	switch {
	case mapped != nil:
		return "unknown " + mapped.Error()
	case outcome.Status == "refused":
		return "refused " + outcome.Code
	default:
		return outcome.Status
	}
}

// readIntentClaimHook is the root claim gate with one action that runs right
// after the next claim, so a late cancellation or withdrawal can be placed
// between a consumed claim and the effect it guards.
type readIntentClaimHook struct {
	root *ComputerIngress
	hook func()
}

func (g *readIntentClaimHook) Lock() { g.root.mu.Lock() }

func (g *readIntentClaimHook) Unlock() {
	hook := g.hook
	g.hook = nil
	g.root.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func readIntentAfterClaim(t *testing.T, computer *ComputerIngress) *readIntentClaimHook {
	t.Helper()
	gate := &readIntentClaimHook{root: computer}
	claims, err := claimcap.New(claimcap.Deps{
		Gate:        gate,
		Revoked:     computer.revoked,
		Valid:       envelope.ValidID,
		Unavailable: workspace.Unavailable,
	})
	if err != nil {
		t.Fatal(err)
	}
	computer.operations = claims
	return gate
}

// readIntentAskedClaims gives computer a claim set of its own whose ID check
// keeps every ID it was asked to claim, which a test reads once the root is
// revoked and the set can no longer be asked.
func readIntentAskedClaims(t *testing.T, computer *ComputerIngress) *[]string {
	t.Helper()
	asked := &[]string{}
	claims, err := claimcap.New(claimcap.Deps{
		Gate:    &computer.mu,
		Revoked: computer.revoked,
		Valid: func(id string) bool {
			*asked = append(*asked, id)
			return envelope.ValidID(id)
		},
		Unavailable: workspace.Unavailable,
	})
	if err != nil {
		t.Fatal(err)
	}
	computer.operations = claims
	return asked
}

// The order in which each operation refuses a captured preview, and whether the
// refusal is known or unknown, is part of the protocol. A refusal or an exact
// replay claims nothing and leaves the root usable.
func TestReadIntentRefusalOrderAndClasses(t *testing.T) {
	ctx := context.Background()
	type owner struct {
		computer *ComputerIngress
		receipt  intent.Receipt
		approval string
	}
	approve := func(t *testing.T, o *owner) {
		o.approval = approveReadAccountFixture(t, o.computer, o.receipt).ApprovalId
	}
	resolve := func(t *testing.T, o *owner) { resolveReadSelectionFixture(t, o.computer, o.receipt) }
	withdraw := func(t *testing.T, o *owner) {
		if _, err := o.computer.withdrawRead(ctx, "setup-withdraw", readWithdrawal{Admission: o.receipt}); err != nil {
			t.Fatal(err)
		}
	}
	promote := func(t *testing.T, o *owner) {
		if _, err := o.computer.promoteRead(ctx, "setup-promote", readIntentPromotion(o.receipt)); err != nil {
			t.Fatal(err)
		}
	}
	deactivate := func(t *testing.T, o *owner) {
		if _, err := o.computer.Deactivate(ctx, "setup-deactivate"); err != nil {
			t.Fatal(err)
		}
	}
	doApprove := func(edit func(*readintent.Confirmation)) func(*owner) string {
		return func(o *owner) string {
			in := readintent.Account(o.receipt)
			if edit != nil {
				edit(&in)
			}
			v, err := o.computer.approveReadAccount(ctx, "probe", in)
			return readIntentClass(v, err)
		}
	}
	doResolve := func(edit func(*readintent.Selection)) func(*owner) string {
		return func(o *owner) string {
			in := readintent.Model(o.receipt)
			if edit != nil {
				edit(&in)
			}
			v, err := o.computer.resolveRead(ctx, "probe", in)
			return readIntentClass(v, err)
		}
	}
	doPromote := func(edit func(*readPromotion)) func(*owner) string {
		return func(o *owner) string {
			in := readIntentPromotion(o.receipt)
			if edit != nil {
				edit(&in)
			}
			v, err := o.computer.promoteRead(ctx, "probe", in)
			return readIntentClass(v, err)
		}
	}
	doWithdraw := func(o *owner) string {
		v, err := o.computer.withdrawRead(ctx, "probe", readWithdrawal{Admission: o.receipt})
		return readIntentClass(v, err)
	}
	crossed := func(o *owner) { o.receipt.StoreRevision = "999" }
	type step = func(*testing.T, *owner)
	for _, test := range []struct {
		name  string
		setup []step
		act   func(*owner) string
		want  string
		claim bool
	}{
		{"promote a withdrawn preview before its account", []step{withdraw}, doPromote(nil), "refused read_intent_withdrawn", false},
		{"promote a withdrawn preview before its approval", []step{approve, withdraw}, doPromote(nil), "refused read_intent_withdrawn", false},
		{"promote without a resolution", []step{approve}, doPromote(nil), "refused read_intent_selection_not_owned", false},
		{"promote a changed replay", []step{approve, resolve, promote}, doPromote(func(in *readPromotion) { in.Prompt = "other" }), "unknown read_intent_conflict", false},
		{"promote an exact replay after deactivation", []step{approve, resolve, promote, deactivate}, doPromote(nil), "ok", false},
		{"promote after deactivation", []step{approve, resolve, deactivate}, doPromote(nil), "unknown read_intent_authority_withdrawn", true},
		{"approve a withdrawn exact replay", []step{approve, withdraw}, doApprove(nil), "refused read_intent_account_retired", false},
		{"approve a changed replay", []step{approve}, doApprove(func(in *readintent.Confirmation) { in.Observation.ExpiresAtMillis = "99" }), "refused read_intent_account_conflict", false},
		{"approve an exact replay after promotion", []step{approve, resolve, promote}, doApprove(nil), "ok", false},
		{"approve an exact replay after deactivation", []step{approve, deactivate}, doApprove(nil), "ok", false},
		{"approve after deactivation", []step{deactivate}, doApprove(nil), "refused read_intent_authority_withdrawn", false},
		{"approve invalid before lookup", nil, func(o *owner) string {
			crossed(o)
			return doApprove(func(in *readintent.Confirmation) { in.ConfirmedPrincipalKey = strings.Repeat("d", 64) })(o)
		}, "refused read_intent_account_invalid", false},
		{"approve crossed", nil, func(o *owner) string { crossed(o); return doApprove(nil)(o) }, "unknown read_intent_not_owned", false},
		{"resolve a withdrawn exact replay", []step{approve, resolve, withdraw}, doResolve(nil), "refused read_intent_account_not_approved", false},
		{"resolve a changed replay", []step{approve, resolve}, doResolve(func(in *readintent.Selection) { in.Profiles[0].Id = "other" }), "refused read_intent_selection_conflict", false},
		{"resolve an exact replay after promotion", []step{approve, resolve, promote}, doResolve(nil), "ok", false},
		{"resolve an exact replay after deactivation", []step{approve, resolve, deactivate}, doResolve(nil), "ok", false},
		{"resolve after deactivation", []step{approve, deactivate}, doResolve(nil), "refused read_intent_authority_withdrawn", false},
		{"resolve invalid policy", []step{approve}, doResolve(func(in *readintent.Selection) {
			in.Policy.Harnesses = append(in.Policy.Harnesses, in.Policy.Harnesses[0])
		}), "refused read_intent_selection_invalid", false},
		{"resolve crossed", []step{approve}, func(o *owner) string { crossed(o); return doResolve(nil)(o) }, "unknown read_intent_not_owned", false},
		{"withdraw a promoted preview", []step{approve, resolve, promote}, doWithdraw, "unknown read_intent_already_promoted", false},
		{"withdraw after deactivation", []step{deactivate}, doWithdraw, "ok", true},
		{"withdraw crossed", nil, func(o *owner) string { crossed(o); return doWithdraw(o) }, "unknown read_intent_not_owned", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, computer, a := readIntentUnapprovedFixture(t)
			computer.setAccountClock(&readintent.Clock{Now: 1})
			o := &owner{
				computer: computer,
				receipt:  a,
			}
			for _, step := range test.setup {
				step(t, o)
			}
			claims := operationClaims(computer)
			if got := test.act(o); got != test.want {
				t.Fatal("outcome", got, "want", test.want)
			}
			if claimed := operationClaims(computer) != claims; claimed != test.claim || f.physical.sends != 0 {
				t.Fatal("claim or send", claimed, f.physical.sends)
			}
			if err := computer.claim("unrelated-operation"); err != nil {
				t.Fatal("a known or pre-claim outcome closed the root", err)
			}
		})
	}
}

// A cancellation or withdrawal that lands after the claim is an unknown outcome
// that closes the root, unless the Chat account policy still refuses before any
// grant exists. A discard is carried out to its end without its caller.
func TestReadIntentLateOutcomesAfterTheClaim(t *testing.T) {
	type late struct {
		ctx      context.Context
		computer *ComputerIngress
		receipt  intent.Receipt
		approval string
	}
	approve := func(l late) string {
		v, err := l.computer.approveReadAccount(l.ctx, "probe", readintent.Account(l.receipt))
		return readIntentClass(v, err)
	}
	resolve := func(l late) string {
		v, err := l.computer.resolveRead(l.ctx, "probe", readintent.Model(l.receipt))
		return readIntentClass(v, err)
	}
	promote := func(l late) string {
		v, err := l.computer.promoteRead(l.ctx, "probe", readIntentPromotion(l.receipt))
		return readIntentClass(v, err)
	}
	withdraw := func(l late) string {
		v, err := l.computer.withdrawRead(l.ctx, "probe", readWithdrawal{Admission: l.receipt})
		return readIntentClass(v, err)
	}
	for _, test := range []struct {
		name     string
		approved bool
		resolved bool
		cancel   bool
		act      func(late) string
		want     string
		poisoned bool
	}{
		{"approve cancelled before the grant", false, false, true, approve, "refused CHAT_ACCOUNT_APPROVAL_CANCELLED", false},
		{"approve withdrawn", false, false, false, approve, "unknown read_intent_account_unconfirmed", true},
		{"resolve cancelled", true, false, true, resolve, "unknown read_intent_selection_unconfirmed", true},
		{"resolve withdrawn", true, false, false, resolve, "unknown read_intent_selection_unconfirmed", true},
		{"promote cancelled", true, true, true, promote, "unknown read_intent_promotion_unconfirmed", true},
		{"withdraw cancelled", false, false, true, withdraw, "ok", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, computer, a := readIntentUnapprovedFixture(t)
			computer.setAccountClock(&readintent.Clock{Now: 1})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l := late{
				ctx:      ctx,
				computer: computer,
				receipt:  a,
			}
			if test.approved {
				l.approval = approveReadAccountFixture(t, computer, a).ApprovalId
			}
			if test.resolved {
				resolveReadSelectionFixture(t, computer, a)
			}
			hook := readIntentAfterClaim(t, computer)
			hook.hook = func() {
				if test.cancel {
					cancel()
				} else if _, err := computer.rootState().Withdraw(); err != nil {
					t.Error(err)
				}
			}
			if got := test.act(l); got != test.want {
				t.Fatal("outcome", got, "want", test.want)
			}
			if !slices.Contains(computer.claimLog.all(), "probe") || computer.rootState().Unknown() != test.poisoned || f.physical.sends != 0 {
				t.Fatal("claim, poison or send", computer.rootState().Unknown(), f.physical.sends)
			}
		})
	}
}

// The Task and Turn IDs are consumed after the claim and before Chat is asked,
// and the Chat owner is captured before the Store admission. Neither is undone
// by a failure of the step that follows.
func TestReadIntentAdmissionConsumesBeforeChatAndCapturesBeforeStore(t *testing.T) {
	admit := func(computer *ComputerIngress, operation, task, running string) (*intent.Receipt, error) {
		return computer.Admit(context.Background(), operation, readIntentAdmission{
			Publication:  computer.receipt(),
			SessionId:    "session",
			TaskId:       task,
			TurnId:       running,
			WorkspaceIds: []string{"work"},
		})
	}
	unadmitted := func(t *testing.T) (*chatComputerFixture, *ComputerIngress, *chatComputerStore) {
		f := newChatComputerFixture(t)
		computer, store, _, _ := f.computer(t)
		return f, computer, store
	}
	t.Run("repeated task or turn", func(t *testing.T) {
		for _, ids := range [][2]string{{"original-read-task", "fresh-turn"}, {"fresh-task", "original-read-turn"}} {
			_, computer, _ := readIntentUnapprovedFixture(t)
			// A later publication of the same approval: the admission before it
			// no longer holds the fence.
			computer.approve(computer.known().Approval)
			computer.store.(*chatComputerStore).revision = 1
			if out, err := admit(computer, "repeated", ids[0], ids[1]); err == nil || out != nil || operationClaimed(computer, "repeated") {
				t.Fatal("consumed identity admitted", ids, out, err)
			}
			if out, err := admit(computer, "fresh", "fresh-task", "fresh-turn"); err != nil || out == nil {
				t.Fatal("fresh identity refused", out, err)
			}
		}
	})
	t.Run("Chat failure", func(t *testing.T) {
		f, computer, store := unadmitted(t)
		f.records.fail = "admit"
		asked := readIntentAskedClaims(t, computer)
		out, err := admit(computer, "lost-chat", "task", "turn")
		if out != nil || err == nil || err.Error() != "CHAT_ADMISSION_UNKNOWN" || !slices.Contains(*asked, "lost-chat") || store.admits != 0 {
			t.Fatal("Chat failure", out, err, store.admits)
		}
		if !computer.rootState().Unknown() {
			t.Fatal("root open after an unconfirmed Chat admission")
		}
	})
	t.Run("Store failure", func(t *testing.T) {
		_, computer, store := unadmitted(t)
		store.fault = "refused"
		out, err := admit(computer, "refused-store", "task", "turn")
		if out != nil || err == nil || err.Error() != "COMPUTER_ADMISSION_UNKNOWN" || store.admits != 1 {
			t.Fatal("Store failure", out, err, store.admits)
		}
		if route, err := computer.route.Selected(); route != nil || err == nil || !computer.rootState().Unknown() {
			t.Fatal("a route was installed or the root left open")
		}
	})
}

// sharedReadIntent is a resolved read intent over the composed Chat facade and
// turn registry, as IntentChat builds them, with a seam after the turn is
// registered and one around the question Chat asks while it queues the turn.
func sharedReadIntent(t *testing.T, registered func(string), asked func(func() bool) bool) (*chatComputerFixture, *ComputerIngress, readPromotion) {
	t.Helper()
	ctx := context.Background()
	f := newChatComputerFixture(t)
	f.physical.distinctViews = true
	computer, _, _, _ := f.computer(t)
	// No check ahead of a Send, so that a Send asks the conversation itself.
	shared := container.IntentChat(f.ingress.Facade, func(ctx context.Context, id string, binding conversationpeer.Binding, live *conversationpeer.Handle, _ func(context.Context) error) error {
		err := f.ingress.Retain(ctx, id, binding, live, nil)
		if registered != nil {
			registered(id)
		}
		return err
	})
	var installed peerport.IntentChat = shared
	if asked != nil {
		installed = askedChat{shared, asked}
	}
	if err := intentsvc.Share(computer.intents, installed, computer.ownChatHost(), computer.publicationIdentity()); err != nil {
		t.Fatal(err)
	}
	a, err := computer.Admit(ctx, "admission", readIntentAdmission{
		Publication:  computer.receipt(),
		SessionId:    "session",
		TaskId:       "task",
		TurnId:       "turn",
		WorkspaceIds: []string{"work"},
	})
	if err != nil {
		t.Fatal(err)
	}
	approveReadAccountFixture(t, computer, *a)
	resolveReadSelectionFixture(t, computer, *a)
	f.physical.account = readintent.Snapshot()
	return f, computer, readIntentPromotion(*a)
}

// askedChat puts asked around the live callback that the real Confirm calls.
type askedChat struct {
	peerport.IntentChat
	asked func(func() bool) bool
}

type askedOwner struct {
	peerport.IntentOwner
	asked func(func() bool) bool
}

type askedTurn struct {
	peerport.IntentTurn
	asked func(func() bool) bool
}

func (c askedChat) Admit(ctx context.Context, params peerport.AdmitParams) (peerport.IntentOwner, error) {
	binding := params.Binding
	digest := params.Digest

	owner, err := c.IntentChat.Admit(ctx, peerport.AdmitParams{
		Binding: binding,
		Digest:  digest,
	})
	return askedOwner{owner, c.asked}, err
}

func (o askedOwner) Promote(ctx context.Context, params peerport.PromoteParams) (peerport.IntentTurn, error) {
	in := params.Promotion
	authorize := params.Authorize

	running, err := o.IntentOwner.Promote(ctx, peerport.PromoteParams{
		Promotion: in,
		Authorize: authorize,
	})
	if running == nil {
		return nil, err
	}
	return askedTurn{running, o.asked}, err
}

func (t askedTurn) Confirm(ctx context.Context, live func() bool) error {
	return t.IntentTurn.Confirm(ctx, func() bool { return t.asked(live) })
}

// errNoPage: nothing was reserved, for want of a page or while Chat was at work.
var errNoPage = errors.New("no page was given")

// readIntentPrepare gives the oldest queued turn its page, which is the first
// half of the Send of a turn: a Send of a turn nobody holds asks for the page and
// sends nothing. It names the operation whose turn got the page.
func readIntentPrepare(f *chatComputerFixture) (string, error) {
	other, err := envelope.NewID()
	if err != nil {
		return "", err
	}
	written := len(f.records.entries)
	if _, err := f.ingress.Live.Send(context.Background(), other); err != nil {
		return "", err
	}
	for _, entry := range f.records.entries[written:] {
		if entry.Kind == "prepared" {
			return entry.Binding.OperationID, nil
		}
	}
	return "", errNoPage
}

// readIntentPrepared is the operation that the next preparation went to.
func readIntentPrepared(t *testing.T, f *chatComputerFixture) string {
	t.Helper()
	operation, err := readIntentPrepare(f)
	if err != nil {
		t.Fatal("prepare", err)
	}
	return operation
}

func readIntentNothingQueued(t *testing.T, f *chatComputerFixture) {
	t.Helper()
	if handle, err := readIntentPrepare(f); handle != "" || !errors.Is(err, chatdomain.ErrTurnNotFound) {
		t.Fatal("a turn was still queued", handle, err)
	}
}

// holdChatWrite creates another conversation and keeps its enqueue write, the
// last of the two, in flight and so Chat's one writer held until open. joined
// opens it too and returns that conversation, which must not have been spoiled.
func holdChatWrite(t *testing.T, f *chatComputerFixture) (open func(), joined func() wire.ChatHandle) {
	blocked, free, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var hook func()
	hook = func() {
		if f.records.entries[len(f.records.entries)-1].Kind != "enqueue" {
			f.records.hook = hook
			return
		}
		close(blocked)
		<-free
	}
	f.records.hook = hook
	var handle *wire.ChatHandle
	var failed error
	go func() {
		defer close(done)
		handle, failed = createTurn(context.Background(), f.ingress, "other", chatComputerInput(false))
	}()
	<-blocked
	var once sync.Once
	open = func() { once.Do(func() { close(free) }) }
	t.Cleanup(open)
	return open, func() wire.ChatHandle {
		t.Helper()
		open()
		<-done
		if failed != nil || handle == nil {
			t.Fatal("the other conversation was spoiled", failed)
		}
		return *handle
	}
}

// Another conversation's journal write holds Chat's one writer. Each write step
// of a promotion waits it out, so the promotion is not spoiled.
func TestReadIntentPromotionWaitsOutAnotherConversationsWrite(t *testing.T) {
	for _, step := range []string{"stage", "confirm"} {
		t.Run(step, func(t *testing.T) {
			var f *chatComputerFixture
			var joined func() wire.ChatHandle
			held := 0
			contend := func() {
				var open func()
				open, joined = holdChatWrite(t, f)
				held = len(f.records.entries)
				time.AfterFunc(50*time.Millisecond, func() {
					// The competitor's enqueue is still the last write.
					if len(f.records.entries) != held || f.records.entries[held-1].Kind != "enqueue" || f.count("promote-conversation") != 0 {
						t.Error("interleaving", f.records.entries)
					}
					open()
				})
			}
			var registered func(string)
			if step == "confirm" {
				registered = func(string) { contend() }
			}
			f, computer, in := sharedReadIntent(t, registered, nil)
			if step == "stage" {
				contend()
			}
			h, err := computer.promoteRead(context.Background(), "promote", in)
			other := joined()
			if err != nil || h == nil || computer.rootState().Unknown() || len(f.records.entries) != held+1 || f.records.entries[held].Kind != "promote-conversation" {
				t.Fatal("promotion spoiled", h, err, len(f.records.entries), held)
			}
			if first, second := readIntentPrepared(t, f), readIntentPrepared(t, f); first != other.Binding.OperationId || second != h.Binding.OperationId {
				t.Fatal("preparation order", first, second)
			}
		})
	}
}

// A write that never finishes ends the wait at its bound. A stage captured
// nothing: it is refused and can be promoted again. A held off Confirm leaves
// the promotion unconfirmed, with a turn that no preparation can reserve.
func TestReadIntentPromotionGivesUpOnAWriteThatNeverFinishes(t *testing.T) {
	for _, step := range []string{"stage", "confirm"} {
		t.Run(step, func(t *testing.T) {
			var f *chatComputerFixture
			var joined func() wire.ChatHandle
			hold := func() { _, joined = holdChatWrite(t, f) }
			var registered func(string)
			if step == "confirm" {
				registered = func(string) { hold() }
			}
			f, computer, in := sharedReadIntent(t, registered, nil)
			if step == "stage" {
				hold()
			}
			type reply struct {
				handle *wire.ChatHandle
				err    error
			}
			done, began := make(chan reply, 1), time.Now()
			go func() {
				h, err := computer.promoteRead(context.Background(), "promote", in)
				done <- reply{h, err}
			}()
			var r reply
			select {
			case r = <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("unbounded wait")
			}
			if waited := time.Since(began); waited < 2*time.Second || r.handle != nil {
				t.Fatal("did not wait for the write", waited, r.handle)
			}
			other := joined()
			want, unknown := "unknown read_intent_promotion_unconfirmed", true
			if step == "stage" {
				want, unknown = "refused CHAT_LIFECYCLE_BUSY", false
			}
			if got := readIntentClass(r.handle, r.err); got != want || computer.rootState().Unknown() != unknown || f.count("promote-conversation") != 0 {
				t.Fatal("outcome", got, f.count("promote-conversation"))
			}
			if got := readIntentPrepared(t, f); got != other.Binding.OperationId {
				t.Fatal("preparation", got, other)
			}
			readIntentNothingQueued(t, f)
			if step == "stage" {
				h, err := computer.promoteRead(context.Background(), "promote-again", in)
				if err != nil || h == nil || readIntentPrepared(t, f) != h.Binding.OperationId {
					t.Fatal("refused promotion not repeatable", h, err)
				}
			}
			if f.physical.sends != 0 {
				t.Fatal("sent", f.physical.sends)
			}
		})
	}
}

// A caller that left, or an authority withdrawn, while the turn was being
// registered, while its queueing was written or while Chat asked about it gets
// no handle, and no preparation can ever reserve that turn, one that arrives
// while Chat asks included: every prepare that follows returns the handle of the
// conversation that was queued for it.
func TestReadIntentPromotionInterruptedBeforeTheHandleStaysUnconfirmed(t *testing.T) {
	for _, wait := range []string{"registry", "journal", "answer"} {
		for _, interrupt := range []string{"cancel", "deactivate"} {
			t.Run(wait+" "+interrupt, func(t *testing.T) {
				ctx := context.Background()
				var f *chatComputerFixture
				registered, during := "", func() {}
				var asked func(func() bool) bool
				if wait == "answer" {
					asked = func(live func() bool) bool {
						if handle, err := readIntentPrepare(f); handle != "" || !errors.Is(err, errNoPage) {
							t.Error("preparation while Chat asks", handle, err)
						}
						during()
						return live()
					}
				}
				f, computer, in := sharedReadIntent(t, func(id string) {
					registered = id
					switch wait {
					case "registry":
						during()
					case "journal":
						// The next write is the queueing of this turn.
						f.records.hook = during
					}
				}, asked)
				earlier, err := createTurn(ctx, f.ingress, "earlier", chatComputerInput(false))
				if err != nil {
					t.Fatal(err)
				}
				call, cancel := context.WithCancel(ctx)
				defer cancel()
				during = func() {
					if interrupt == "cancel" {
						cancel()
					} else if _, err := computer.Deactivate(ctx, "interrupt"); err != nil {
						t.Error(err)
					}
				}
				h, err := computer.promoteRead(call, "promote", in)
				if h != nil || readIntentClass(h, err) != "unknown read_intent_promotion_unconfirmed" || !computer.rootState().Unknown() || registered == "" {
					t.Fatal("interrupted promotion", h, err)
				}
				admits := f.count("admit")
				if again, err := computer.promoteRead(ctx, "replay", in); again != nil || readIntentClass(again, err) != "unknown read_intent_unavailable" || f.count("admit") != admits {
					t.Fatal("unconfirmed promotion replayed or replaced", again, err)
				}
				// Only a turn whose checks passed is written; one refused after
				// its write is cancelled by the same writer.
				queued := 0
				if wait != "registry" {
					queued = 1
				}
				if f.count("promote-conversation") != queued || f.count("cancel") != queued {
					t.Fatal("queue writes", f.count("promote-conversation"), f.count("cancel"))
				}
				actual := heldTurn{registered, f.ingress}
				later, err := createTurn(ctx, f.ingress, "later", chatComputerInput(false))
				if err != nil {
					t.Fatal(err)
				}
				for n, own := range []*wire.ChatHandle{earlier, later} {
					if got := readIntentPrepared(t, f); got != own.Binding.OperationId {
						t.Fatal("preparation taken by another turn", n, got, own.HandleId)
					}
				}
				readIntentNothingQueued(t, f)
				if wait == "registry" {
					// Nothing is queued, so the question for its page finds no turn.
					if err := actual.Send(ctx); !errors.Is(err, chatdomain.ErrTurnNotFound) {
						t.Fatal("staged turn sent", err)
					}
				} else if result, err := actual.Result(ctx); err != nil || result.Code != "NOT_DISPATCHED" || result.Outcome != "cancelled" {
					t.Fatal("withdrawn turn", result, err)
				}
				if f.physical.sends != 0 {
					t.Fatal("unconfirmed promotion sent", f.physical.sends)
				}
			})
		}
	}
}

// The requests these tests make of the read intents' owner. Production reaches
// the same owner in process, through chat.readonly.*.
type (
	readIntentAdmission struct {
		Publication  wire.ComputerAuthorityPublication
		SessionId    string
		TaskId       string
		TurnId       string
		WorkspaceIds []string
	}
	readApproved struct {
		Admission    intent.Receipt
		ApprovalId   string
		PrincipalKey string
	}
	readResolved struct {
		Admission  intent.Receipt
		Selection  wire.BrowserSelection
		Resolution wire.BrowserResolution
		Required   wire.BrowserRequiredControls
	}
	readPromotion struct {
		Admission  intent.Receipt
		Selection  wire.BrowserSelection
		Resolution wire.BrowserResolution
		Required   wire.BrowserRequiredControls
		Prompt     string
	}
	readWithdrawal struct {
		Admission intent.Receipt
	}
	readWithdrawn struct {
		Admission intent.Receipt
	}
)

func (s *ComputerIngress) Admit(ctx context.Context, operation string, in readIntentAdmission) (*intent.Receipt, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	out, err := s.intents.Admit(ctx, intentsvc.AdmitCommand{
		OperationID:  operation,
		Publication:  mapping.PublicationFromWire(in.Publication),
		SessionID:    in.SessionId,
		TaskID:       in.TaskId,
		TurnID:       in.TurnId,
		WorkspaceIDs: in.WorkspaceIds,
		Digest:       hex.EncodeToString(digest[:]),
	})
	if err != nil {
		return nil, err
	}
	return &out.Receipt, nil
}

func (s *ComputerIngress) approveReadAccount(ctx context.Context, operation string, in readintent.Confirmation) (*readApproved, error) {
	seen := in.Observation
	out, err := s.intents.Approve(ctx, intentsvc.ApproveCommand{
		OperationID: operation,
		Receipt:     in.Admission,
		Confirmation: intentsvc.Confirmation{
			ConfirmedPrincipalKey: in.ConfirmedPrincipalKey,
			State:                 seen.State,
			Source:                seen.Source,
			PrincipalKey:          seen.PrincipalKey,
			ObservedAtMillis:      seen.ObservedAtMillis,
			ExpiresAtMillis:       seen.ExpiresAtMillis,
		},
	})
	if err != nil {
		return nil, err
	}
	return &readApproved{
		Admission:    in.Admission,
		ApprovalId:   out.Approved.ApprovalID,
		PrincipalKey: out.Approved.PrincipalKey,
	}, nil
}

// resolveRead resolves as the read-only task does: the wire arrays mapped by
// Chat's policy mapping over its contract and resolved by Chat's resolver.
func (s *ComputerIngress) resolveRead(ctx context.Context, operation string, in readintent.Selection) (*readResolved, error) {
	raw, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	requested := in.Requested
	resolver := intentsvc.Previews{Service: s.intents}.For(func() (peerport.IntentCatalogue, error) {
		asked := &chatv1.ReadSubmit{}
		shown, err := json.Marshal(map[string]any{
			"policy":   in.Policy,
			"profiles": in.Profiles,
		})
		if err != nil {
			return nil, err
		}
		if err := protojson.Unmarshal(shown, asked); err != nil {
			return nil, err
		}
		var cmd readsvc.SubmitCommand
		err = turnrpc.ConfigureRead(asked, &cmd)
		if err != nil {
			return nil, err
		}
		return readCatalogue{cmd.Policy, cmd.Profiles}, nil
	},
		func(intent.Capture) bool { return true })
	out, err := resolver.Resolve(ctx, intentsvc.ResolveCommand{
		OperationID: operation,
		Receipt:     in.Admission,
		Digest:      sha256.Sum256(raw),
		Request: intent.Request{
			Harness: requested.Harness,
			Model:   requested.Model,
			Effort:  requested.Effort,
			Mode:    requested.Mode,
		},
	})
	if err != nil {
		return nil, err
	}
	c := out.Capture
	r := c.Resolution
	return &readResolved{
		Admission: in.Admission,
		Selection: wire.BrowserSelection(wireReadSelection(c.Selection)),
		Resolution: wire.BrowserResolution{
			RequestedAlias:    r.RequestedAlias,
			RequestedExecutor: r.RequestedExecutor,
			RequestedEffort:   r.RequestedEffort,
			RequestedMode:     r.RequestedMode,
			Resolved:          wireReadSelection(r.Resolved),
			ConfigSHA256:      r.ConfigSHA256,
			TranslationId:     r.TranslationID,
		},
		Required: wire.BrowserRequiredControls{
			Model:     c.Required.Model,
			Effort:    c.Required.Effort,
			Mode:      c.Required.Mode,
			Connector: c.Required.Connector,
		},
	}, nil
}

type readCatalogue struct {
	policy   selection.TaskPolicy
	profiles []selection.BrowserProfile
}

func (c readCatalogue) Resolve(params peerport.ResolveParams) (*intent.Capture, error) {
	requested := params.Request
	account := params.Account

	out, err := selectioncap.New().Resolve(capabilityport.ResolveParams{
		Policy: c.policy,
		Requested: selection.ModelRequest{
			Harness:       requested.Harness,
			Model:         requested.Model,
			Effort:        requested.Effort,
			RequestedMode: requested.Mode,
		},
		Profiles:  c.profiles,
		AccountID: account,
	})
	if err != nil {
		return nil, err
	}
	r := out.Resolution
	return &intent.Capture{Selection: intent.Selection(out.Selection),
		Resolution: intent.Resolution{
			RequestedAlias:    r.RequestedAlias,
			RequestedExecutor: r.RequestedExecutor,
			RequestedEffort:   r.RequestedEffort,
			RequestedMode:     r.RequestedMode,
			Resolved:          intent.Selection(r.Resolved),
			ConfigSHA256:      r.ConfigSHA256,
			TranslationID:     r.TranslationID,
		},
		Required: intent.Controls(out.Required)}, nil
}

func wireReadSelection(s intent.Selection) wire.BrowserSelection {
	return wire.BrowserSelection{
		Provider:         s.Provider,
		Alias:            s.Alias,
		AccountId:        s.AccountID,
		ModelId:          s.ModelID,
		Effort:           s.Effort,
		Mode:             s.Mode,
		ToolsEnabled:     s.ToolsEnabled,
		ConnectorId:      s.ConnectorID,
		ConnectorGrantId: s.ConnectorGrantID,
	}
}

func portReadSelection(s wire.BrowserSelection) intent.Selection {
	return intent.Selection{
		Provider:         s.Provider,
		Alias:            s.Alias,
		AccountID:        s.AccountId,
		ModelID:          s.ModelId,
		Effort:           s.Effort,
		Mode:             s.Mode,
		ToolsEnabled:     s.ToolsEnabled,
		ConnectorID:      s.ConnectorId,
		ConnectorGrantID: s.ConnectorGrantId,
	}
}

func (s *ComputerIngress) promoteRead(ctx context.Context, operation string, in readPromotion) (*wire.ChatHandle, error) {
	r := in.Resolution
	out, err := s.intents.Promote(ctx, intentsvc.PromoteCommand{
		OperationID: operation,
		Receipt:     in.Admission,
		Promotion: intent.Promotion{
			Prompt:    in.Prompt,
			Selection: portReadSelection(in.Selection),
			Resolution: intent.Resolution{
				RequestedAlias:    r.RequestedAlias,
				RequestedExecutor: r.RequestedExecutor,
				RequestedEffort:   r.RequestedEffort,
				RequestedMode:     r.RequestedMode,
				Resolved:          portReadSelection(r.Resolved),
				ConfigSHA256:      r.ConfigSHA256,
				TranslationID:     r.TranslationId,
			},
			Required: intent.Controls{
				Model:     in.Required.Model,
				Effort:    in.Required.Effort,
				Mode:      in.Required.Mode,
				Connector: in.Required.Connector,
			},
		},
	})
	if err != nil {
		return nil, err
	}
	b := out.Handle.Binding
	return &wire.ChatHandle{
		HandleId: out.Handle.ID,
		Binding: wire.ChatTurnBinding{
			ProfileId:         b.ProfileID,
			BackendGeneration: b.BackendGeneration,
			OwnerId:           b.OwnerID,
			SessionId:         b.SessionID,
			TaskId:            b.TaskID,
			TaskEpoch:         envelope.Decimal(b.TaskEpoch),
			ParticipantId:     b.ParticipantID,
			TurnId:            b.TurnID,
			OperationId:       b.OperationID,
			TurnGeneration:    envelope.Decimal(b.TurnGeneration),
		},
	}, nil
}

func (s *ComputerIngress) withdrawRead(ctx context.Context, operation string, in readWithdrawal) (*readWithdrawn, error) {
	if err := s.intents.Withdraw(ctx, intentsvc.WithdrawCommand{
		OperationID: operation,
		Receipt:     in.Admission,
	}); err != nil {
		return nil, err
	}
	return &readWithdrawn{Admission: in.Admission}, nil
}

// readAccountOutcome renders what came of a call as its caller may rely on it:
// only an explicit refusal is known, and any other failure stays unknown.
func readAccountOutcome(err error) (*envelope.Outcome, error) {
	var refusal computerdomain.IntentRefusal
	if errors.As(err, &refusal) {
		return &envelope.Outcome{
			Status: "refused",
			Code:   refusal.Error(),
		}, nil
	}
	if err != nil {
		return nil, err
	}
	return &envelope.Outcome{Status: "ok"}, nil
}

func (s *ComputerIngress) setAccountClock(clock peerport.IntentClock) {
	s.approvals = clock
}

func (s *ComputerIngress) attachChat(t *testing.T, chat *lifecyclecap.Capability) {
	t.Helper()
	if err := intentsvc.Attach(s.intents, container.IntentChat(conversationpeer.New(chat), nil)); err != nil {
		t.Fatal(err)
	}
}
