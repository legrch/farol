package container

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	chatlifecycle "github.com/legrch/farol/modules/chat/app/services/lifecycle"
	"github.com/legrch/farol/modules/chat/contracts/conversation"
	browserdesktop "github.com/legrch/farol/modules/chat/desktop/browser"
	turndesktop "github.com/legrch/farol/modules/chat/desktop/turn"
	"github.com/legrch/farol/modules/chat/domain/journal"
	"github.com/legrch/farol/modules/chat/infra/browser"
	chatcodec "github.com/legrch/farol/modules/chat/infra/codec"
	"github.com/legrch/farol/modules/chat/infra/gate"
	"github.com/legrch/farol/modules/chat/infra/intent"
	"github.com/legrch/farol/modules/chat/infra/result"
	computerpeer "github.com/legrch/farol/modules/computer/app/ports/peer"
	intentsvc "github.com/legrch/farol/modules/computer/app/services/intent"
	operationsvc "github.com/legrch/farol/modules/computer/app/services/operation"
	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	intentdesktop "github.com/legrch/farol/modules/computer/desktop/intent"
	"github.com/legrch/farol/pkg/ipc"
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
				computer.setAccountClock(&accountSendClock{now: 1})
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

// readOnlyPeer is the desktop's side of one read-only ChatGPT task over the real
// owners: the prepared task in a state directory, Computer's intent and read
// route, Chat's turns and the pipe.
type readOnlyPeer struct {
	*taskWireTestPeer
	f     *chatComputerFixture
	store *chatComputerStore
	files *computerWorkspaceFixture
	facts wire.ChatTaskFacts
	at    wire.ComputerAuthorityPublication
}

const readOnlyTaskID = "0f8b6c52-3a1d-4e7b-9c14-2d5a8f6b1e90"

func newReadOnlyPeer(t *testing.T) *readOnlyPeer {
	t.Helper()
	f := newChatComputerFixture(t)
	computer, store, native, _ := f.computer(t)
	computer.known().Publication.SettingsRevision = "1"
	computer.known().Publication.PublishOperationID = "publication"
	computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
	computer.setAccountClock(&accountSendClock{now: 1})
	f.physical.account = accountSendSnapshot()
	directory := t.TempDir()
	state := func(open func(string) error) error { return open(directory) }
	r := owners{conversations: f.ingress, ingress: computer}
	if err := r.openOperations(state, "test"); err != nil {
		t.Fatal(err)
	}
	account, build, work, generation := strings.Repeat("c", 64), "test", "work", "3"
	return &readOnlyPeer{taskWireTestPeer: chatComputerWireConnectOwned(t, f, computer, &r), f: f, store: store, files: native, at: computer.receipt(),
		facts: wire.ChatTaskFacts{BuildId: "test", Settings: &wire.ChatTaskSettings{Account: &account, AccountBuildId: &build, ComputerGeneration: "3",
			VerifiedWorkspaceId: &work, VerifiedGeneration: &generation, Workspaces: []wire.ChatTaskWorkspace{{WorkspaceId: "work", Identified: true}}}}}
}

func (p *readOnlyPeer) prepare() wire.ChatReadonlyPrepared {
	return taskWireTestData[wire.ChatReadonlyPrepared](p.t, p.call("chat.readonly.prepare", "readonly-prepare", chatComputerWireJSON(p.t, wire.ChatReadonlyPrepare{
		OperationId: readOnlyTaskID, SessionId: "session", TurnId: "readonly-turn", WorkspaceId: "work", WorkspaceLabel: "Work", RelativePath: "note.md", Publication: p.at, Facts: p.facts,
	})), "ChatReadonlyPrepared")
}

func (p *readOnlyPeer) approve() {
	in := readAccountInput(wire.ChatComputerAdmissionResponse{})
	taskWireTestData[wire.Empty](p.t, p.call("chat.readonly.approve", "readonly-approve", chatComputerWireJSON(p.t, wire.ChatReadonlyApprove{
		OperationId: readOnlyTaskID, ConfirmedPrincipalKey: in.ConfirmedPrincipalKey, Observation: in.Observation})), "Empty")
}

func (p *readOnlyPeer) asked(operation string) wire.Response {
	in := readSelectionInput(wire.ChatComputerAdmissionResponse{})
	return p.call("chat.readonly.submit", operation, chatComputerWireJSON(p.t, wire.ChatReadonlySubmit{
		OperationId: readOnlyTaskID, Facts: p.facts, Saved: true, Confirmed: true, Policy: in.Policy, Profiles: in.Profiles, Requested: in.Requested}))
}

func (p *readOnlyPeer) submit(operation string) wire.ChatReadonlySubmitted {
	return taskWireTestData[wire.ChatReadonlySubmitted](p.t, p.asked(operation), "ChatReadonlySubmitted")
}

func TestAReadOnlyTaskIsSentOnceOverTheRealOwners(t *testing.T) {
	p := newReadOnlyPeer(t)
	if got := p.prepare(); got.Bytes != "4" || got.ContextCharacters != 4 || p.files.calls != 1 || p.f.physical.prepares != 0 {
		t.Fatal(got, p.files.calls)
	}
	if got := p.submit("without-account"); got.Code == nil || *got.Code != "CHATGPT_ACCOUNT_CONFIRMATION_INVALID" || got.Started != nil || got.Dropped {
		t.Fatal(got)
	}
	p.approve()
	got := p.submit("send")
	if got.Code != nil || !got.Sent || got.Started == nil || got.Started.Handle.Binding.TaskId != readOnlyTaskID || got.Started.Selection.ModelId != "controlled-model" {
		t.Fatal(got)
	}
	if p.f.physical.sends != 1 || p.f.count("promote-conversation") != 1 || p.f.count("dispatch") != 1 {
		t.Fatal(p.f.physical.sends, p.f.count("dispatch"))
	}
	// Neither the task nor its turn is sent again.
	if again := p.asked("send-again"); again.Result == nil || again.Result.Status != "unknown" || again.Result.Code == nil || *again.Result.Code != "CHATGPT_CONVERSATION_UNCONFIRMED" {
		t.Fatal(again)
	}
	dispatched := taskWireTestData[wire.ChatDispatched](t, p.call("chat.conversation.dispatch", "again", chatComputerWireJSON(t, wire.ChatDispatch{HandleId: got.Started.Handle.HandleId})), "ChatDispatched")
	if !dispatched.Sent || p.f.physical.sends != 1 {
		t.Fatal(dispatched, p.f.physical.sends)
	}
	discard := p.call("chat.readonly.discard", "discard", chatComputerWireJSON(t, wire.ChatReadonlyDiscard{OperationId: readOnlyTaskID}))
	if discard.Result == nil || discard.Result.Status != "refused" || discard.Result.Code == nil || *discard.Result.Code != "CHATGPT_CONVERSATION_REFUSED" {
		t.Fatal(discard)
	}
}

func TestADiscardedReadOnlyTaskLeavesNoIntent(t *testing.T) {
	p := newReadOnlyPeer(t)
	p.prepare()
	taskWireTestData[wire.Empty](t, p.call("chat.readonly.discard", "discard", chatComputerWireJSON(t, wire.ChatReadonlyDiscard{OperationId: readOnlyTaskID})), "Empty")
	if p.f.count("cancel") != 1 || p.f.count("acknowledge") != 1 {
		t.Fatal("the intent was not withdrawn")
	}
	if got := p.submit("late"); got.Code == nil || *got.Code != "CHATGPT_TASK_PREVIEW_NOT_FOUND" || p.f.physical.prepares != 0 {
		t.Fatal(got)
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

// readIntentClass renders an outcome as a caller sees it: a known refusal, an
// unknown outcome with its error string, or success.
func readIntentClass(value any, err error) string {
	outcome, mapped := readAccountOutcome("Empty", wire.Empty{}, err)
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
	claims, err := operationsvc.New(operationsvc.Dependencies{Gate: gate, Revoked: computer.revoked, Valid: desktop.ValidID, Unavailable: workspacect.StoreUnavailable})
	if err != nil {
		t.Fatal(err)
	}
	computer.operations = claims
	return gate
}

// The order in which each operation refuses a captured preview, and whether the
// refusal is known or unknown, is part of the protocol. A refusal or an exact
// replay claims nothing and leaves the root usable.
func TestReadIntentRefusalOrderAndClasses(t *testing.T) {
	ctx := context.Background()
	type owner struct {
		computer *ComputerIngress
		receipt  wire.ChatComputerAdmissionResponse
		approval string
	}
	approve := func(t *testing.T, o *owner) {
		o.approval = approveReadAccountFixture(t, o.computer, o.receipt).ApprovalId
	}
	resolve := func(t *testing.T, o *owner) { resolveReadSelectionFixture(t, o.computer, o.receipt) }
	withdraw := func(t *testing.T, o *owner) {
		if _, err := o.computer.withdrawRead(ctx, "setup-withdraw", wire.ChatReadIntentWithdraw{Admission: o.receipt}); err != nil {
			t.Fatal(err)
		}
	}
	revoke := func(t *testing.T, o *owner) {
		if _, err := o.computer.revokeReadAccount(ctx, "setup-revoke", wire.ChatReadIntentAccountRevoke{Admission: o.receipt, ApprovalId: o.approval}); err != nil {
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
	doApprove := func(edit func(*wire.ChatReadIntentAccountApprove)) func(*owner) string {
		return func(o *owner) string {
			in := readAccountInput(o.receipt)
			if edit != nil {
				edit(&in)
			}
			v, err := o.computer.approveReadAccount(ctx, "probe", in)
			return readIntentClass(v, err)
		}
	}
	doResolve := func(edit func(*wire.ChatReadIntentResolve)) func(*owner) string {
		return func(o *owner) string {
			in := readSelectionInput(o.receipt)
			if edit != nil {
				edit(&in)
			}
			v, err := o.computer.resolveRead(ctx, "probe", in)
			return readIntentClass(v, err)
		}
	}
	doPromote := func(edit func(*wire.ChatReadIntentPromote)) func(*owner) string {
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
		v, err := o.computer.withdrawRead(ctx, "probe", wire.ChatReadIntentWithdraw{Admission: o.receipt})
		return readIntentClass(v, err)
	}
	doRevoke := func(o *owner) string {
		v, err := o.computer.revokeReadAccount(ctx, "probe", wire.ChatReadIntentAccountRevoke{Admission: o.receipt, ApprovalId: o.approval})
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
		{"promote a withdrawn preview before its revocation", []step{approve, revoke, withdraw}, doPromote(nil), "refused read_intent_withdrawn", false},
		{"promote a revoked account before its selection", []step{approve, revoke}, doPromote(nil), "refused read_intent_account_not_approved", false},
		{"promote without a resolution", []step{approve}, doPromote(nil), "refused read_intent_selection_not_owned", false},
		{"promote a changed replay", []step{approve, resolve, promote}, doPromote(func(in *wire.ChatReadIntentPromote) { in.Prompt = "other" }), "unknown read_intent_conflict", false},
		{"promote an exact replay after revocation", []step{approve, resolve, promote, revoke}, doPromote(nil), "ok", false},
		{"promote an exact replay after deactivation", []step{approve, resolve, promote, deactivate}, doPromote(nil), "ok", false},
		{"promote after deactivation", []step{approve, resolve, deactivate}, doPromote(nil), "unknown read_intent_authority_withdrawn", true},
		{"promote invalid", nil, doPromote(func(in *wire.ChatReadIntentPromote) { in.Prompt = "" }), "unknown read_intent_invalid", false},
		{"approve a withdrawn exact replay", []step{approve, withdraw}, doApprove(nil), "refused read_intent_account_retired", false},
		{"approve a revoked exact replay", []step{approve, revoke}, doApprove(nil), "refused read_intent_account_retired", false},
		{"approve a changed replay", []step{approve}, doApprove(func(in *wire.ChatReadIntentAccountApprove) { in.Observation.ExpiresAtMillis = "99" }), "refused read_intent_account_conflict", false},
		{"approve an exact replay after promotion", []step{approve, resolve, promote}, doApprove(nil), "ok", false},
		{"approve an exact replay after deactivation", []step{approve, deactivate}, doApprove(nil), "ok", false},
		{"approve after deactivation", []step{deactivate}, doApprove(nil), "refused read_intent_authority_withdrawn", false},
		{"approve invalid before lookup", nil, func(o *owner) string {
			crossed(o)
			return doApprove(func(in *wire.ChatReadIntentAccountApprove) { in.ConfirmedPrincipalKey = strings.Repeat("d", 64) })(o)
		}, "refused read_intent_account_invalid", false},
		{"approve crossed", nil, func(o *owner) string { crossed(o); return doApprove(nil)(o) }, "unknown read_intent_not_owned", false},
		{"resolve a revoked exact replay", []step{approve, resolve, revoke}, doResolve(nil), "refused read_intent_account_not_approved", false},
		{"resolve a withdrawn exact replay", []step{approve, resolve, withdraw}, doResolve(nil), "refused read_intent_account_not_approved", false},
		{"resolve a changed replay", []step{approve, resolve}, doResolve(func(in *wire.ChatReadIntentResolve) { in.Profiles[0].Id = "other" }), "refused read_intent_selection_conflict", false},
		{"resolve an exact replay after promotion", []step{approve, resolve, promote}, doResolve(nil), "ok", false},
		{"resolve an exact replay after deactivation", []step{approve, resolve, deactivate}, doResolve(nil), "ok", false},
		{"resolve after deactivation", []step{approve, deactivate}, doResolve(nil), "refused read_intent_authority_withdrawn", false},
		{"resolve invalid policy", []step{approve}, doResolve(func(in *wire.ChatReadIntentResolve) {
			in.Policy.Harnesses = append(in.Policy.Harnesses, in.Policy.Harnesses[0])
		}), "refused read_intent_selection_invalid", false},
		{"resolve crossed", []step{approve}, func(o *owner) string { crossed(o); return doResolve(nil)(o) }, "unknown read_intent_not_owned", false},
		{"withdraw a promoted preview", []step{approve, resolve, promote}, doWithdraw, "unknown read_intent_already_promoted", false},
		{"withdraw after deactivation", []step{deactivate}, doWithdraw, "ok", true},
		{"withdraw crossed", nil, func(o *owner) string { crossed(o); return doWithdraw(o) }, "unknown read_intent_not_owned", false},
		{"revoke without an approval", nil, func(o *owner) string { o.approval = "unowned"; return doRevoke(o) }, "refused read_intent_account_not_owned", false},
		{"revoke after withdrawal", []step{approve, withdraw}, doRevoke, "ok", true},
		{"revoke after promotion", []step{approve, resolve, promote}, doRevoke, "ok", true},
		{"revoke after deactivation", []step{approve, deactivate}, doRevoke, "ok", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, computer, a := readIntentUnapprovedFixture(t)
			computer.setAccountClock(&accountSendClock{now: 1})
			o := &owner{computer: computer, receipt: a}
			for _, step := range test.setup {
				step(t, o)
			}
			claims := computer.claims().Len()
			if got := test.act(o); got != test.want {
				t.Fatal("outcome", got, "want", test.want)
			}
			if claimed := computer.claims().Len() != claims; claimed != test.claim || f.physical.sends != 0 {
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
// grant exists.
func TestReadIntentLateOutcomesAfterTheClaim(t *testing.T) {
	type late struct {
		ctx      context.Context
		computer *ComputerIngress
		receipt  wire.ChatComputerAdmissionResponse
		approval string
	}
	approve := func(l late) string {
		v, err := l.computer.approveReadAccount(l.ctx, "probe", readAccountInput(l.receipt))
		return readIntentClass(v, err)
	}
	resolve := func(l late) string {
		v, err := l.computer.resolveRead(l.ctx, "probe", readSelectionInput(l.receipt))
		return readIntentClass(v, err)
	}
	promote := func(l late) string {
		v, err := l.computer.promoteRead(l.ctx, "probe", readIntentPromotion(l.receipt))
		return readIntentClass(v, err)
	}
	withdraw := func(l late) string {
		v, err := l.computer.withdrawRead(l.ctx, "probe", wire.ChatReadIntentWithdraw{Admission: l.receipt})
		return readIntentClass(v, err)
	}
	revoke := func(l late) string {
		v, err := l.computer.revokeReadAccount(l.ctx, "probe", wire.ChatReadIntentAccountRevoke{Admission: l.receipt, ApprovalId: l.approval})
		return readIntentClass(v, err)
	}
	for _, test := range []struct {
		name               string
		approved, resolved bool
		cancel             bool
		act                func(late) string
		want               string
		poisoned           bool
	}{
		{"approve cancelled before the grant", false, false, true, approve, "refused CHAT_ACCOUNT_APPROVAL_CANCELLED", false},
		{"approve withdrawn", false, false, false, approve, "unknown read_intent_account_unconfirmed", true},
		{"resolve cancelled", true, false, true, resolve, "unknown read_intent_selection_unconfirmed", true},
		{"resolve withdrawn", true, false, false, resolve, "unknown read_intent_selection_unconfirmed", true},
		{"promote cancelled", true, true, true, promote, "unknown read_intent_promotion_unconfirmed", true},
		{"withdraw cancelled", false, false, true, withdraw, "unknown read_intent_withdrawal_unconfirmed", true},
		{"revoke cancelled", true, false, true, revoke, "unknown read_intent_account_revoke_unconfirmed", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, computer, a := readIntentUnapprovedFixture(t)
			computer.setAccountClock(&accountSendClock{now: 1})
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			l := late{ctx: ctx, computer: computer, receipt: a}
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
			if !operationClaimed(computer, "probe") || computer.rootState().Unknown() != test.poisoned || f.physical.sends != 0 {
				t.Fatal("claim, poison or send", computer.rootState().Unknown(), f.physical.sends)
			}
		})
	}
}

// The Task and Turn IDs are consumed after the claim and before Chat is asked,
// and the Chat owner is captured before the Store admission. Neither is undone
// by a failure of the step that follows.
func TestReadIntentAdmissionConsumesBeforeChatAndCapturesBeforeStore(t *testing.T) {
	admit := func(computer *ComputerIngress, operation, task, turn string) (*wire.ChatComputerAdmissionResponse, error) {
		return computer.Admit(context.Background(), operation, wire.ChatComputerAdmissionRequest{
			Publication: computer.receipt(), SessionId: "session", TaskId: task, TurnId: turn, WorkspaceIds: []string{"work"},
		})
	}
	unadmitted := func(t *testing.T) (*chatComputerFixture, *ComputerIngress, *chatComputerStore) {
		f := newChatComputerFixture(t)
		computer, store, _, _ := f.computer(t)
		computer.known().Publication.SettingsRevision = "1"
		computer.known().Publication.PublishOperationID = "publication"
		computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
		return f, computer, store
	}
	t.Run("repeated task or turn", func(t *testing.T) {
		for _, ids := range [][2]string{{"original-read-task", "fresh-turn"}, {"fresh-task", "original-read-turn"}} {
			_, computer, _ := readIntentUnapprovedFixture(t)
			computer.rootState().SetActive(false)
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
		f.journal.fail = "admit"
		out, err := admit(computer, "lost-chat", "task", "turn")
		if out != nil || err == nil || err.Error() != "CHAT_ADMISSION_UNKNOWN" || !operationClaimed(computer, "lost-chat") || store.admits != 0 {
			t.Fatal("Chat failure", out, err, store.admits)
		}
		tasks, turns := computer.reads().Consumed()
		if _, captured := computer.reads().Lookup("lost-chat"); !tasks["task"] || !turns["turn"] || captured || !computer.rootState().Unknown() {
			t.Fatal("identities not consumed before Chat")
		}
	})
	t.Run("Store failure", func(t *testing.T) {
		_, computer, store := unadmitted(t)
		store.fault = "refused"
		out, err := admit(computer, "refused-store", "task", "turn")
		if out != nil || err == nil || err.Error() != "COMPUTER_ADMISSION_UNKNOWN" || store.admits != 1 {
			t.Fatal("Store failure", out, err, store.admits)
		}
		c, ok := computer.reads().Lookup("refused-store")
		if !ok || c.Owner() == nil || c.Admitted() || c.Routed() || c.Activated() || heldRoute(computer) != nil || !computer.rootState().Unknown() {
			t.Fatal("Chat owner not captured before the Store")
		}
	})
}

// sharedReadIntent is a resolved read intent over the composed Chat facade and
// turn registry, as shareChat builds them, with a seam after the turn is
// registered and one around the question Chat asks while it queues the turn.
func sharedReadIntent(t *testing.T, registered func(string), asked func(func() bool) bool) (*chatComputerFixture, *ComputerIngress, wire.ChatReadIntentPromote) {
	t.Helper()
	ctx := context.Background()
	f := newChatComputerFixture(t)
	f.physical.distinctViews = true
	computer, _, _, _ := f.computer(t)
	computer.known().Publication.SettingsRevision = "1"
	computer.known().Publication.PublishOperationID = "publication"
	computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
	shared := intentChat(f.ingress.Facade(), func(id string, binding conversation.Binding, live *conversation.Handle, beforeSend func(context.Context) error) (string, conversation.Binding) {
		h := f.ingress.Retain(id, binding, live, beforeSend)
		if registered != nil {
			registered(h.ID)
		}
		return h.ID, h.Binding
	})
	var installed computerpeer.IntentChat = shared
	if asked != nil {
		installed = askedChat{shared, asked}
	}
	if _, err := computer.intents.Share(ctx, intentsvc.ShareCommand{Chat: installed}); err != nil {
		t.Fatal(err)
	}
	a, err := computer.Admit(ctx, "admission", wire.ChatComputerAdmissionRequest{Publication: computer.receipt(), SessionId: "session", TaskId: "task", TurnId: "turn", WorkspaceIds: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	approveReadAccountFixture(t, computer, *a)
	resolveReadSelectionFixture(t, computer, *a)
	f.physical.account = accountSendSnapshot()
	return f, computer, readIntentPromotion(*a)
}

// askedChat puts asked around the live callback that the real Confirm calls.
type askedChat struct {
	computerpeer.IntentChat
	asked func(func() bool) bool
}
type askedOwner struct {
	computerpeer.IntentOwner
	asked func(func() bool) bool
}
type askedTurn struct {
	computerpeer.IntentTurn
	asked func(func() bool) bool
}

func (c askedChat) Admit(ctx context.Context, binding computerpeer.IntentBinding, digest string) (computerpeer.IntentOwner, error) {
	owner, err := c.IntentChat.Admit(ctx, binding, digest)
	return askedOwner{owner, c.asked}, err
}
func (o askedOwner) Promote(ctx context.Context, in computerpeer.IntentPromotion, authorize func(context.Context, computerpeer.IntentSend) error) (computerpeer.IntentTurn, error) {
	turn, err := o.IntentOwner.Promote(ctx, in, authorize)
	if turn == nil {
		return nil, err
	}
	return askedTurn{turn, o.asked}, err
}
func (t askedTurn) Confirm(ctx context.Context, live func() bool) error {
	return t.IntentTurn.Confirm(ctx, func() bool { return t.asked(live) })
}

func readIntentPrepare(f *chatComputerFixture, operation string) (*desktop.Outcome, error) {
	deadline := desktop.Decimal(uint64(time.Now().Add(10 * time.Second).UnixMilli()))
	body := []byte(`{"deadlineMillis":"` + string(deadline) + `"}`)
	return f.ingress.Methods()["chat.conversation.prepare"].Handle(context.Background(), desktop.Request{RequestID: operation, OperationID: operation, Body: body})
}

// readIntentPrepared is the turn that the next preparation went to.
func readIntentPrepared(t *testing.T, f *chatComputerFixture, operation string) wire.ChatHandle {
	t.Helper()
	out, err := readIntentPrepare(f, operation)
	if err != nil || out == nil || out.Status != "ok" {
		t.Fatal("prepare", out, err)
	}
	var prepared wire.ChatPrepared
	if err := json.Unmarshal(out.Data, &prepared); err != nil {
		t.Fatal(err)
	}
	return prepared.Handle
}

func readIntentNothingQueued(t *testing.T, f *chatComputerFixture) {
	t.Helper()
	var failure *conversation.Failure
	if out, err := readIntentPrepare(f, "prepare-none"); out != nil || !errors.As(err, &failure) || failure.Code != "CHAT_NOT_FOUND" {
		t.Fatal("a turn was still queued", out, err)
	}
}

// holdChatWrite creates another conversation and keeps its enqueue write, the
// last of the two, in flight and so Chat's one writer held until open. joined
// opens it too and returns that conversation, which must not have been spoiled.
func holdChatWrite(t *testing.T, f *chatComputerFixture) (open func(), joined func() wire.ChatHandle) {
	blocked, free, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var hook func()
	hook = func() {
		if f.journal.entries[len(f.journal.entries)-1].Kind != "enqueue" {
			f.journal.hook = hook
			return
		}
		close(blocked)
		<-free
	}
	f.journal.hook = hook
	var handle *wire.ChatHandle
	var failed error
	go func() {
		defer close(done)
		handle, failed = turndesktop.FixtureOf(f.ingress.Ingress).Create(context.Background(), "other", chatComputerInput(false))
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
				held = len(f.journal.entries)
				time.AfterFunc(50*time.Millisecond, func() {
					// The competitor's enqueue is still the last write.
					if len(f.journal.entries) != held || f.journal.entries[held-1].Kind != "enqueue" || f.count("promote-conversation") != 0 {
						t.Error("interleaving", f.journal.entries)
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
			if err != nil || h == nil || computer.rootState().Unknown() || len(f.journal.entries) != held+1 || f.journal.entries[held].Kind != "promote-conversation" {
				t.Fatal("promotion spoiled", h, err, len(f.journal.entries), held)
			}
			if first, second := readIntentPrepared(t, f, "prepare-0"), readIntentPrepared(t, f, "prepare-1"); first != other || second != *h {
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
			if got := readIntentPrepared(t, f, "prepare-other"); got != other {
				t.Fatal("preparation", got, other)
			}
			readIntentNothingQueued(t, f)
			if step == "stage" {
				h, err := computer.promoteRead(context.Background(), "promote-again", in)
				if err != nil || h == nil || readIntentPrepared(t, f, "prepare-again") != *h {
					t.Fatal("refused promotion not repeatable", h, err)
				}
			}
			if f.physical.sends != 0 {
				t.Fatal("sent", f.physical.sends)
			}
		})
	}
}

// Promotion waits for Chat's writer, which here only a browser reply on the same
// pipe releases. Promotion leaves the pipe reader, so the reply is read, both
// requests finish and nothing is poisoned.
func TestReadIntentPromotionLetsTheBrowserReplyThatFreesChatBeRead(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	scope := journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	peer := wire.Context{ProfileId: scope.ProfileID, BackendGeneration: scope.BackendGeneration}
	exchange, err := browserdesktop.New(ctx, peer)
	if err != nil {
		t.Fatal(err)
	}
	// The composed Chat owner, over the exchange that the pipe serves.
	adapter, err := browser.New(ctx, browser.Scope{ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration}, exchange, chatComputerClock{})
	if err != nil {
		t.Fatal(err)
	}
	retained, err := result.NewMemory(ctx, scope, result.TextLimits())
	if err != nil {
		t.Fatal(err)
	}
	journal := &chatComputerJournal{}
	service, err := chatlifecycle.New(ctx, scope, chatlifecycle.Dependencies{Gate: gate.New(), Journal: journal, Browser: adapter, Results: retained, ResultBytesLimit: chatlifecycle.OutputBytesLimit, IntentDigests: intent.SHA256{}, Codec: chatcodec.Lifecycle{}})
	if err != nil {
		t.Fatal(err)
	}
	ingress, err := NewChatIngress(conversation.New(service), peer, "owner")
	if err != nil {
		t.Fatal(err)
	}
	f := &chatComputerFixture{ingress: ingress, service: service, journal: journal, physical: &chatComputerPhysical{}}
	computer, _, _, _ := f.computer(t)
	computer.known().Publication.SettingsRevision = "1"
	computer.known().Publication.PublishOperationID = "publication"
	computer.known().Publication.ApprovalDigest = strings.Repeat("a", 64)
	// The composed runtime: the relay shares Chat before the first admission.
	relay, err := NewChatComputerIngress(f.ingress, computer)
	if err != nil {
		t.Fatal(err)
	}
	a, err := computer.Admit(ctx, "admission", wire.ChatComputerAdmissionRequest{Publication: computer.receipt(), SessionId: "session", TaskId: "task", TurnId: "turn", WorkspaceIds: []string{"work"}})
	if err != nil {
		t.Fatal(err)
	}
	approveReadAccountFixture(t, computer, *a)
	resolveReadSelectionFixture(t, computer, *a)
	methods, err := (&nativeRuntime{owners: owners{conversations: f.ingress, ingress: computer, browser: exchange, chatComputer: relay}}).Methods()
	if err != nil {
		t.Fatal(err)
	}
	earlier, err := turndesktop.FixtureOf(f.ingress.Ingress).Create(ctx, "earlier", chatComputerInput(false))
	if err != nil {
		t.Fatal(err)
	}
	p := taskWireTestConnectMethods(t, methods, peer)
	replies := make(chan wire.Response, 8)
	go func() {
		defer close(replies)
		for {
			raw, err := ipc.ReadFrame(p.out)
			if err != nil {
				return
			}
			var response wire.Response
			if json.Unmarshal(raw, &response) != nil {
				return
			}
			replies <- response
		}
	}()
	send := func(method, operation string, body any) string {
		id, at := p.nextID(), peer
		raw, err := json.Marshal(wire.Request{Jsonrpc: "2.0", Id: id, Method: method, Params: wire.Call{Context: &at, OperationId: taskWireOptional(operation), Body: []byte(chatComputerWireJSON(t, body))}})
		if err != nil {
			t.Fatal(err)
		}
		if err := ipc.WriteFrame(p.in, raw); err != nil {
			t.Fatal("write", err)
		}
		return id
	}
	early := map[string]wire.Response{}
	await := func(id string) wire.Outcome {
		for {
			if r, found := early[id]; found {
				if r.Result == nil || r.Result.Status != "ok" {
					t.Fatalf("request failed: %+v %+v", r.Result, r.Error)
				}
				return *r.Result
			}
			select {
			case r, open := <-replies:
				if !open || r.Id == nil {
					t.Fatal("pipe ended")
				}
				early[*r.Id] = r
			case <-time.After(4 * time.Second):
				t.Fatal("no reply", id)
			}
		}
	}
	soon := func() string {
		return desktop.Decimal(uint64(time.Now().Add(4 * time.Second).UnixMilli()))
	}
	prepare := send("chat.conversation.prepare", "prepare", wire.ChatDeadline{DeadlineMillis: soon()})
	var next wire.BrowserNextResult
	if err := json.Unmarshal(await(send("chat.browser.next", "", wire.BrowserNext{DeadlineMillis: soon()})).Data, &next); err != nil || next.Command == nil || next.Command.Kind != "prepare" {
		t.Fatal("browser command", next, err)
	}
	var command wire.BrowserPrepare
	if err := json.Unmarshal(next.Command.Body, &command); err != nil {
		t.Fatal(err)
	}
	// The preparation now holds Chat's writer until the browser answers.
	promotion := send("chat.readintent.promote", "promote", readIntentPromotion(*a))
	body, err := json.Marshal(wire.BrowserPrepared{Readiness: "ready", Binding: wire.BrowserBinding{ProviderState: "home", Lease: command.Lease, ViewId: "view", ViewGeneration: command.Lease.SlotGeneration, DocumentGeneration: command.Lease.SlotGeneration}})
	if err != nil {
		t.Fatal(err)
	}
	answer := send("chat.browser.reply", next.Command.CommandId, wire.BrowserReply{CommandId: next.Command.CommandId, Kind: next.Command.Kind, Body: body})
	var prepared wire.ChatPrepared
	if err := json.Unmarshal(await(prepare).Data, &prepared); err != nil || prepared.Handle != *earlier {
		t.Fatal(prepared, err)
	}
	await(promotion)
	await(answer)
	if computer.rootState().Unknown() || f.count("prepared") != 1 || f.count("promote-conversation") != 1 {
		t.Fatal("poisoned or unqueued", f.count("prepared"), f.count("promote-conversation"))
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
						var failure *conversation.Failure
						if out, err := readIntentPrepare(f, "prepare-during"); out != nil || !errors.As(err, &failure) || failure.Code != "CHAT_LIFECYCLE_BUSY" {
							t.Error("preparation while Chat asks", out, err)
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
						f.journal.hook = during
					}
				}, asked)
				conversations := turndesktop.FixtureOf(f.ingress.Ingress)
				earlier, err := conversations.Create(ctx, "earlier", chatComputerInput(false))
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
				actual, err := f.ingress.Get(registered)
				if err != nil {
					t.Fatal(err)
				}
				later, err := conversations.Create(ctx, "later", chatComputerInput(false))
				if err != nil {
					t.Fatal(err)
				}
				for n, own := range []*wire.ChatHandle{earlier, later} {
					if got := readIntentPrepared(t, f, "prepare-"+strconv.Itoa(n)); got != *own {
						t.Fatal("preparation taken by another turn", n, got, *own)
					}
				}
				readIntentNothingQueued(t, f)
				var failure *conversation.Failure
				if wait == "registry" {
					if err := actual.Conversation.Send(ctx, 10000); !errors.As(err, &failure) || failure.Code != "CHAT_TRANSITION" {
						t.Fatal("staged turn sent", err)
					}
				} else if result, err := actual.Conversation.Result(ctx); err != nil || result.Code != "NOT_DISPATCHED" || result.Outcome != "cancelled" {
					t.Fatal("withdrawn turn", result, err)
				}
				if f.physical.sends != 0 {
					t.Fatal("unconfirmed promotion sent", f.physical.sends)
				}
			})
		}
	}
}

// The read intents moved to the computer module. These keep the composition
// tests' calls, and their view of the captured previews, over the same root.
func (s *ComputerIngress) Admit(ctx context.Context, operation string, in wire.ChatComputerAdmissionRequest) (*wire.ChatComputerAdmissionResponse, error) {
	return s.intentDesktop().Admit(ctx, operation, in)
}
func (s *ComputerIngress) approveReadAccount(ctx context.Context, operation string, in wire.ChatReadIntentAccountApprove) (*wire.ChatReadIntentAccountApproved, error) {
	return s.intentDesktop().Approve(ctx, operation, in)
}
func (s *ComputerIngress) revokeReadAccount(ctx context.Context, operation string, in wire.ChatReadIntentAccountRevoke) (*wire.ChatReadIntentWithdrawn, error) {
	return s.intentDesktop().Revoke(ctx, operation, in)
}
func (s *ComputerIngress) resolveRead(ctx context.Context, operation string, in wire.ChatReadIntentResolve) (*wire.ChatReadIntentResolved, error) {
	return s.intentDesktop().Resolve(ctx, operation, in)
}
func (s *ComputerIngress) promoteRead(ctx context.Context, operation string, in wire.ChatReadIntentPromote) (*wire.ChatHandle, error) {
	return s.intentDesktop().Promote(ctx, operation, in)
}
func (s *ComputerIngress) withdrawRead(ctx context.Context, operation string, in wire.ChatReadIntentWithdraw) (*wire.ChatReadIntentWithdrawn, error) {
	return s.intentDesktop().Withdraw(ctx, operation, in)
}
func readAccountOutcome(shape string, value any, err error) (*desktop.Outcome, error) {
	return intentdesktop.Outcome(shape, value, err)
}
func (s *ComputerIngress) reads() intentsvc.Fixture { return intentsvc.FixtureOf(s.intents) }
func (s *ComputerIngress) capturedRead(a wire.ChatComputerAdmissionResponse) (intentsvc.Preview, error) {
	return s.reads().Captured(computerpeer.IntentReceipt{OwnerID: a.OwnerId, SessionID: a.SessionId, TaskID: a.TaskId, TaskEpoch: a.TaskEpoch, ParticipantID: a.ParticipantId, TurnID: a.TurnId, Generation: a.Generation, OperationID: a.AdmissionOperationId, StoreRevision: a.StoreRevision})
}
func (s *ComputerIngress) setAccountClock(clock computerpeer.IntentClock) {
	s.reads().SetApprovals(clock)
}
func (s *ComputerIngress) attachChat(t *testing.T, chat *chatlifecycle.Service) {
	t.Helper()
	if _, err := s.intents.Attach(context.Background(), intentsvc.AttachCommand{Chat: intentChat(conversation.New(chat), nil)}); err != nil {
		t.Fatal(err)
	}
}

// consumed counts the Task and Turn IDs the root has admitted.
func (s *ComputerIngress) consumed() int {
	tasks, turns := s.reads().Consumed()
	return len(tasks) + len(turns)
}
