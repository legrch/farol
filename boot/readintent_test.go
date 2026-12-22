package boot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/contracts/conversation"
	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	"github.com/legrch/farol/transport/desktop"
)

// Real app/facade/ingress composition with injected Computer, persistence and
// physical browser ports. This is neither native storage nor a live provider.
func readIntentUnapprovedFixture(t *testing.T) (*chatComputerFixture, *ComputerIngress, wire.ChatComputerAdmissionResponse) {
	f, computer, admission, _ := readIntentUnapprovedWireFixture(t)
	return f, computer, admission
}

func readIntentUnapprovedWireFixture(t *testing.T) (*chatComputerFixture, *ComputerIngress, wire.ChatComputerAdmissionResponse, *ChatComputerIngress) {
	t.Helper()
	f := newChatComputerFixture(t)
	computer, _, native, _ := f.computer(t)
	computer.known().Publication.SettingsRevision = "1"
	computer.known().Publication.PublishOperationID = "publication"
	computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
	relay, err := NewChatComputerIngress(f.ingress, computer)
	if err != nil {
		t.Fatal(err)
	}
	a, err := computer.Admit(context.Background(), "original-read-admission", wire.ChatComputerAdmissionRequest{
		Publication: computer.receipt(), SessionId: "session", TaskId: "original-read-task", TurnId: "original-read-turn", WorkspaceIds: []string{"work"},
	})
	if err != nil || a == nil {
		t.Fatal("read admission", a, err)
	}
	read := computerInvoke(t, computer.Methods()["computer.workspace.read"], wire.ComputerReadRequest{
		OwnerId: a.OwnerId, SessionId: a.SessionId, TaskId: a.TaskId, TaskEpoch: a.TaskEpoch,
		ParticipantId: a.ParticipantId, TurnId: a.TurnId, Generation: a.Generation,
		CallId: "selected-file-read", WorkspaceId: "work", RelativePath: "note.md",
	})
	if read.Status != "ok" || native.calls != 1 || f.physical.sends != 0 {
		t.Fatal("captured read", read, native.calls)
	}
	return f, computer, *a, relay
}

func readIntentFixture(t *testing.T) (*chatComputerFixture, *ComputerIngress, wire.ChatComputerAdmissionResponse) {
	t.Helper()
	f, computer, a := readIntentUnapprovedFixture(t)
	approveReadAccountFixture(t, computer, a)
	resolveReadSelectionFixture(t, computer, a)
	f.physical.account = accountSendSnapshot()
	return f, computer, a
}

func readIntentPromotion(a wire.ChatComputerAdmissionResponse) wire.ChatReadIntentPromote {
	in := chatComputerInput(false)
	in.Selection.AccountId = strings.Repeat("c", 64)
	in.Resolution.Resolved = in.Selection
	in.Resolution.ConfigSHA256 = "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e"
	return wire.ChatReadIntentPromote{Admission: a, Selection: in.Selection, Resolution: in.Resolution, Required: in.Required, Prompt: "Explain the selected text: test"}
}

func TestReadIntentSameOwnerPromotionAndFollow(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	ctx := context.Background()
	in := readIntentPromotion(a)
	h, err := computer.promoteRead(ctx, "explicit-send", in)
	if err != nil || h == nil {
		t.Fatal("promote", h, err)
	}
	if h.Binding.TaskId != a.TaskId || h.Binding.TurnId != a.TurnId || h.Binding.OperationId != a.AdmissionOperationId || h.Binding.ParticipantId != a.ParticipantId || f.count("admit") != 1 || f.physical.sends != 0 {
		t.Fatal("promotion replaced owner or sent", h)
	}
	entries := len(f.journal.entries)
	claims := computer.claims().Len()
	exactAgain, err := computer.promoteRead(ctx, "explicit-send", in)
	if err != nil || !reflect.DeepEqual(h, exactAgain) || len(f.journal.entries) != entries || computer.claims().Len() != claims {
		t.Fatal("same-command known replay changed ownership", exactAgain, err)
	}
	again, err := computer.promoteRead(ctx, "duplicate-ui-command", in)
	if err != nil || !reflect.DeepEqual(h, again) || len(f.journal.entries) != entries || computer.claims().Len() != claims {
		t.Fatal("known replay created another owner or write", again, err)
	}
	p, err := f.ingress.Facade().PrepareNext(ctx, 10000)
	if err != nil || p.Binding.OperationID != a.AdmissionOperationId {
		t.Fatal("prepare original", p, err)
	}
	actual, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	if err := actual.Send(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err := actual.Conversation.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	frames, err := actual.Conversation.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	useful := false
	for _, frame := range frames {
		if frame.Type == "response.completed" {
			t.Fatal("terminal before useful output")
		}
		useful = useful || frame.Type == "response.output_text.delta"
	}
	if !useful {
		t.Fatal("no useful incremental output")
	}
	result := f.finish(t, actual)
	retained, err := actual.Conversation.Result(ctx)
	if err != nil || retained.Text != result.Text || f.physical.sends != 1 {
		t.Fatal("retained result replay", retained, err)
	}
	next := chatComputerInput(false)
	next.Selection, next.Resolution = in.Selection, in.Resolution
	next.PreviousHandle = &h.HandleId
	follow, err := turndesktop.FixtureOf(f.ingress.Ingress).Create(ctx, "next-turn", next)
	if err != nil || follow.Binding.TaskId != a.TaskId || follow.Binding.ParticipantId != a.ParticipantId || follow.Binding.TurnId == a.TurnId || follow.Binding.OperationId == a.AdmissionOperationId {
		t.Fatal("same conversation follow", follow, err)
	}
	preparedFollow, err := f.ingress.Facade().PrepareNext(ctx, 10000)
	if err != nil || preparedFollow.ConversationID != result.ConversationID {
		t.Fatal("follow-up changed provider conversation", preparedFollow, err)
	}
	second, err := f.ingress.Get(follow.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	if err := second.Conversation.Send(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err := second.Conversation.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	secondResult := f.finish(t, second)
	if secondResult.ConversationID != result.ConversationID || f.physical.sends != 2 {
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
	if _, err := f.ingress.Facade().PrepareNext(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	if _, err := computer.Deactivate(ctx, "revoke-after-queue"); err != nil {
		t.Fatal(err)
	}
	actual, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	before := len(f.journal.entries)
	if err := actual.Send(ctx, 10000); err == nil || f.physical.sends != 0 || len(f.journal.entries) != before {
		t.Fatal("revoked queued intent reached Send", err)
	}
}

func TestReadIntentExplicitWithdrawalClosesCapturedAdmission(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	ctx := context.Background()
	r, err := computer.withdrawRead(ctx, "explicit-discard", wire.ChatReadIntentWithdraw{Admission: a})
	if err != nil || r == nil || r.Admission != a || f.physical.sends != 0 || f.count("cancel") != 1 || f.count("acknowledge") != 1 {
		t.Fatal("withdraw", r, err)
	}
	claims, entries := computer.claims().Len(), len(f.journal.entries)
	for _, command := range []string{"explicit-discard", "duplicate-discard"} {
		v, err := computer.withdrawRead(ctx, command, wire.ChatReadIntentWithdraw{Admission: a})
		if err != nil || v == nil || *v != *r || computer.claims().Len() != claims || len(f.journal.entries) != entries {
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
	command := wire.ChatReadIntentWithdraw{Admission: a}
	first, err := computer.withdrawRead(ctx, "original-discard", command)
	if err != nil || first == nil {
		t.Fatal("withdraw", first, err)
	}
	claims, entries := computer.claims().Len(), len(f.journal.entries)
	handle, promoteErr := computer.promoteRead(ctx, "late-send", readIntentPromotion(a))
	if handle != nil || promoteErr == nil || computer.claims().Len() != claims || len(f.journal.entries) != entries || f.physical.sends != 0 {
		t.Fatal("late promotion had an effect", handle, promoteErr, computer.claims().Len()-claims, len(f.journal.entries)-entries, f.physical.sends)
	}
	outcome, err := readAccountOutcome("ChatHandle", handle, promoteErr)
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
	r, err := computer.withdrawRead(ctx, "withdraw-with-many", wire.ChatReadIntentWithdraw{Admission: a})
	if err != nil || r == nil || r.Admission != a || f.physical.sends != 0 || f.count("cancel") != 1 || f.count("acknowledge") != 1 {
		t.Fatal("withdrawal refused with settled claims present", r, err)
	}
	if v, err := computer.withdrawRead(ctx, "withdraw-again", wire.ChatReadIntentWithdraw{Admission: a}); err != nil || v == nil || *v != *r {
		t.Fatal("known withdrawal replay refused", v, err)
	}
	if got, err := computer.Deactivate(ctx, "deactivate-with-many"); err != nil || got == nil {
		t.Fatal("Deactivate refused with settled claims present", got, err)
	}
}

func TestReadIntentRevokedDuringVerifyNeverPhysicallySends(t *testing.T) {
	for _, raw := range []bool{false, true} {
		t.Run(map[bool]string{false: "ingress", true: "direct-handle"}[raw], func(t *testing.T) {
			f, computer, a := readIntentFixture(t)
			ctx := context.Background()
			h, err := computer.promoteRead(ctx, "promote", readIntentPromotion(a))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.ingress.Facade().PrepareNext(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			actual, err := f.ingress.Get(h.HandleId)
			if err != nil {
				t.Fatal(err)
			}
			verified := false
			f.physical.verifyHook = func() {
				verified = true
				if _, err := computer.Deactivate(ctx, "revoke-during-verification"); err != nil {
					t.Fatal(err)
				}
			}
			if raw {
				err = actual.Conversation.Send(ctx, 10000)
			} else {
				err = actual.Send(ctx, 10000)
			}
			if err != nil || !verified || f.physical.sends != 0 || f.count("dispatch") != 1 || f.count("send-settled") != 1 {
				t.Fatal("revoked disclosure sent or failed to settle", err, verified, f.physical.sends)
			}
			result, err := actual.Conversation.Result(ctx)
			if err != nil || result.Outcome != "failed" || result.Code != "SEND_NOT_SENT" || result.Text != "" || result.Complete {
				t.Fatal("known not-sent result not retained", result, err)
			}
			before := len(f.journal.entries)
			if err := actual.Conversation.Send(ctx, 10000); err == nil || f.physical.sends != 0 || len(f.journal.entries) != before {
				t.Fatal("refused disclosure retried", err)
			}
			retained, err := actual.Conversation.Result(ctx)
			if err != nil || !reflect.DeepEqual(retained, result) {
				t.Fatal("retained refusal changed", retained, err)
			}
		})
	}
}

func TestReadIntentCrossedReceiptCannotSelectActualOwner(t *testing.T) {
	for _, field := range []string{"OwnerId", "SessionId", "TaskId", "TaskEpoch", "ParticipantId", "TurnId", "Generation", "AdmissionOperationId", "StoreRevision"} {
		t.Run(field, func(t *testing.T) {
			f, computer, a := readIntentFixture(t)
			v := reflect.ValueOf(&a).Elem().FieldByName(field)
			if field == "TaskEpoch" || field == "Generation" || field == "StoreRevision" {
				v.SetString("99")
			} else {
				v.SetString("crossed")
			}
			before := len(f.journal.entries)
			if h, err := computer.promoteRead(context.Background(), "crossed", readIntentPromotion(a)); err == nil || h != nil || len(f.journal.entries) != before || f.physical.sends != 0 {
				t.Fatal("crossed owner accepted", h, err)
			}
		})
	}
}

func TestReadIntentUnknownPromotionCannotDispatchOrWithdraw(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	f.journal.fail = "promote-conversation"
	h, err := computer.promoteRead(context.Background(), "lost-reply", readIntentPromotion(a))
	if err == nil || h != nil {
		t.Fatal("uncertain promotion accepted", h, err)
	}
	if out, mapped := readAccountOutcome("ChatHandle", h, err); mapped == nil {
		t.Fatal("uncertain promotion became known", out)
	}
	// The Computer root itself is fenced, not only the Chat owner.
	claims := computer.claims().Len()
	if computer.claim("unrelated-operation") == nil || computer.claims().Len() != claims {
		t.Fatal("uncertain promotion left the root open")
	}
	before := len(f.journal.entries)
	f.journal.fail = ""
	if h, err := computer.promoteRead(context.Background(), "replacement", readIntentPromotion(a)); err == nil || h != nil {
		t.Fatal("unknown promotion retried")
	}
	if r, err := computer.withdrawRead(context.Background(), "cleanup", wire.ChatReadIntentWithdraw{Admission: a}); err == nil || r != nil || len(f.journal.entries) != before || f.physical.sends != 0 {
		t.Fatal("unknown owner replayed or cleaned", r, err)
	}
}

func TestReadIntentWithdrawnAuthorityPreventsPromotion(t *testing.T) {
	f, computer, a := readIntentFixture(t)
	if _, err := computer.Deactivate(context.Background(), "settings-change"); err != nil {
		t.Fatal(err)
	}
	before := len(f.journal.entries)
	if h, err := computer.promoteRead(context.Background(), "stale-preview-send", readIntentPromotion(a)); err == nil || h != nil || len(f.journal.entries) != before || f.physical.sends != 0 {
		t.Fatal("stale preview promoted", h, err)
	}
	// Revocation does not silently discard the user's intent. Its actual owner
	// can still be explicitly withdrawn without another admission or Send.
	if _, err := computer.withdrawRead(context.Background(), "discard-stale-preview", wire.ChatReadIntentWithdraw{Admission: a}); err != nil {
		t.Fatal(err)
	}
}

func TestReadIntentFramedReadPromotionAndWithdrawal(t *testing.T) {
	for _, promote := range []bool{false, true} {
		t.Run(map[bool]string{false: "withdraw", true: "promote"}[promote], func(t *testing.T) {
			f := newChatComputerFixture(t)
			computer, _, native, _ := f.computer(t)
			computer.known().Publication.SettingsRevision = "1"
			computer.known().Publication.PublishOperationID = "publication"
			computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
			peer := chatComputerWireConnect(t, f, computer)
			a := taskWireTestData[wire.ChatComputerAdmissionResponse](t, peer.call("chat.turn", "wire-read-admission", chatComputerWireJSON(t, wire.ChatComputerAdmissionRequest{
				Publication: computer.receipt(), SessionId: "session", TaskId: "wire-task", TurnId: "wire-turn", WorkspaceIds: []string{"work"},
			})), "ChatComputerAdmissionResponse")
			read := taskWireTestData[wire.ComputerReadResponse](t, peer.call("computer.workspace.read", "", chatComputerWireJSON(t, wire.ComputerReadRequest{
				OwnerId: a.OwnerId, SessionId: a.SessionId, TaskId: a.TaskId, TaskEpoch: a.TaskEpoch, ParticipantId: a.ParticipantId,
				TurnId: a.TurnId, Generation: a.Generation, CallId: "file-read", WorkspaceId: "work", RelativePath: "note.md",
			})), "ComputerReadResponse")
			if read.Text != "test" || native.calls != 1 {
				t.Fatal("read result", read)
			}
			if promote {
				computer.accountClock = &accountSendClock{now: 1}
				_ = taskWireTestData[wire.ChatReadIntentAccountApproved](t, peer.call("chat.readintent.account.approve", "wire-account", chatComputerWireJSON(t, readAccountInput(a))), "ChatReadIntentAccountApproved")
				_ = taskWireTestData[wire.ChatReadIntentResolved](t, peer.call("chat.readintent.resolve", "wire-resolve", chatComputerWireJSON(t, readSelectionInput(a))), "ChatReadIntentResolved")
				h := taskWireTestData[wire.ChatHandle](t, peer.call("chat.readintent.promote", "wire-send", chatComputerWireJSON(t, readIntentPromotion(a))), "ChatHandle")
				if h.Binding.OperationId != a.AdmissionOperationId || f.count("promote-conversation") != 1 {
					t.Fatal("promotion mapping", h)
				}
			} else {
				out := taskWireTestData[wire.ChatReadIntentWithdrawn](t, peer.call("chat.readintent.withdraw", "wire-discard", chatComputerWireJSON(t, wire.ChatReadIntentWithdraw{Admission: a})), "ChatReadIntentWithdrawn")
				if out.Admission != a || f.count("cancel") != 1 || f.count("acknowledge") != 1 {
					t.Fatal("withdrawal mapping", out)
				}
				claims := computer.claims().Len()
				late := peer.call("chat.readintent.promote", "wire-late-send", chatComputerWireJSON(t, readIntentPromotion(a)))
				if late.Result == nil || late.Result.Status != "refused" || late.Result.Code == nil || *late.Result.Code != "read_intent_withdrawn" || computer.claims().Len() != claims {
					t.Fatal("late framed promotion", late)
				}
				if err := computer.claim("unrelated-operation"); err != nil {
					t.Fatal("late framed promotion closed the root", err)
				}
			}
			if f.physical.sends != 0 {
				t.Fatal("transport dispatched provider")
			}
		})
	}
}

func readChatStateFixture(t *testing.T, s *ChatIngress, h wire.ChatHandle) wire.ChatState {
	t.Helper()
	raw, err := json.Marshal(wire.ChatHandleRequest{HandleId: h.HandleId})
	if err != nil {
		t.Fatal(err)
	}
	out, err := s.Methods()["chat.conversation.state"].Handle(context.Background(), desktop.Request{RequestID: "state-read", Body: raw})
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
	if _, err = f.ingress.Facade().PrepareNext(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	owned, err := f.ingress.Get(h.HandleId)
	if err != nil {
		t.Fatal(err)
	}
	if err = owned.Send(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		if err = owned.Conversation.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	if readChatStateFixture(t, f.ingress, *h).HasResult {
		t.Fatal("delta mistaken for terminal result")
	}
	result := f.finish(t, owned)
	writes, sends := len(f.journal.entries), f.physical.sends
	for n := 0; n < 3; n++ {
		observed := readChatStateFixture(t, f.ingress, *h)
		if !observed.HasResult || !observed.DeliveryAcknowledged || !observed.LifecycleSettled || !observed.Released || !observed.FollowReady || observed.ConversationId != result.ConversationID {
			t.Fatal(observed)
		}
	}
	if len(f.journal.entries) != writes || f.physical.sends != sends {
		t.Fatal("state read had effects")
	}
	next := chatComputerInput(false)
	next.Selection, next.Resolution = promote.Selection, promote.Resolution
	next.PreviousHandle = &h.HandleId
	successor, err := turndesktop.FixtureOf(f.ingress.Ingress).Create(ctx, "follow", next)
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
	method, ok := f.ingress.Methods()["chat.conversation.state"]
	if !ok || method.Handle == nil || method.Concurrent || method.AfterReply != nil {
		t.Fatal("expected a serialized state read without a delivery callback")
	}
	valid := chatComputerWireJSON(t, wire.ChatHandleRequest{HandleId: h.HandleId})
	before := readChatStateFixture(t, f.ingress, *h)
	writes := len(f.journal.entries)
	for _, tc := range []struct{ name, operation, body string }{
		{"effect", "unwanted-effect", valid},
		{"unowned", "", `{"handleId":"unowned"}`},
		{"duplicate", "", `{"handleId":"unowned",` + valid[1:]},
		{"extra", "", `{"prompt":"unexpected",` + valid[1:]},
		{"trailing", "", valid + ` {}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := method.Handle(context.Background(), desktop.Request{RequestID: "read", OperationID: tc.operation, Body: []byte(tc.body)})
			if err != nil || out == nil || out.Status != "refused" || out.Code != "invalid_ingress_request" || len(out.Data) != 0 {
				t.Fatal("expected an empty invalid-request refusal", out, err)
			}
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := method.Handle(ctx, desktop.Request{RequestID: "cancelled", Body: []byte(valid)})
	var failure *conversation.Failure
	if out != nil || !errors.As(err, &failure) || failure.Code != "CHAT_LIFECYCLE_CANCELLED" || failure.Retry != "never" {
		t.Fatal("expected cancellation from the live owner without a state payload", out, err)
	}
	if after := readChatStateFixture(t, f.ingress, *h); after != before || len(f.journal.entries) != writes || f.physical.sends != 0 {
		t.Fatal("invalid or cancelled state request mutated the conversation")
	}
}
