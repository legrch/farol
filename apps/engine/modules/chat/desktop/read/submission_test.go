package read

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

var key = strings.Repeat("b", 64)

func sending() wire.ChatReadonlySubmit {
	model := "alias"
	return wire.ChatReadonlySubmit{OperationId: id, Facts: wire.ChatTaskFacts{BuildId: "build"}, Saved: true, Confirmed: true, Requested: wire.ChatModelRequest{Model: &model},
		Profiles: []wire.ChatBrowserModelProfile{},
		Policy:   wire.ChatModelPolicy{DefaultHarness: "h", Harnesses: []wire.ChatHarnessPolicy{{Name: "h", DefaultModel: "alias", Models: []wire.ChatConfiguredModel{{Alias: "alias", Model: "m"}}}}}}
}

func captured() peer.ReadCapture {
	return peer.ReadCapture{Selection: selection.Selection{Provider: "farol", Alias: "chatgpt", AccountID: key, ModelID: "m", Effort: "high", Mode: "standard"},
		Resolution: selection.ModelResolution{ConfigSHA256: strings.Repeat("c", 64)}}
}

func submitted(t *testing.T, owner *owned, body wire.ChatReadonlySubmit) wire.ChatReadonlySubmitted {
	t.Helper()
	out := call(t, owner, "submit", "send", body)
	var answer wire.ChatReadonlySubmitted
	if err := json.Unmarshal(out.Data, &answer); err != nil || out.Status != "ok" || wire.Validate("ChatReadonlySubmitted", out.Data) != nil {
		t.Fatal(out, err)
	}
	return answer
}

func TestAnApprovalIsTakenWhole(t *testing.T) {
	owner := &owned{}
	out := call(t, owner, "approve", "envelope", wire.ChatReadonlyApprove{OperationId: id, ConfirmedPrincipalKey: key,
		Observation: wire.BrowserAccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: key, ObservedAtMillis: "1", ExpiresAtMillis: "20"}})
	want := service.ApproveCommand{OperationID: "envelope", ID: id, PrincipalKey: key,
		Seen: approval.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: key, ObservedAtMillis: 1, ExpiresAtMillis: 20}}
	if out.Status != "ok" || string(out.Data) != "{}" || owner.said != want {
		t.Fatal(out, owner.said)
	}
}

func TestASendIsTakenWholeAndAnswersItsTurn(t *testing.T) {
	turn := peer.ReadTurn{HandleID: "handle", Binding: peer.ReadBinding{ProfileID: "p", BackendGeneration: "b", OwnerID: "o", SessionID: "s", TaskID: "t", TaskEpoch: 1, ParticipantID: "a", TurnID: "u", OperationID: "i", TurnGeneration: 2}}
	owner := &owned{sent: service.SubmitResult{Sent: true, Started: &service.Started{Turn: turn, Capture: captured()}}}
	answer := submitted(t, owner, sending())
	if !answer.Sent || answer.Dropped || answer.Code != nil || answer.Started.Handle.HandleId != "handle" || answer.Started.Handle.Binding.TurnGeneration != "2" || answer.Started.Selection.AccountId != key {
		t.Fatal(answer)
	}
	got := owner.said.(service.SubmitCommand)
	if got.OperationID != "send" || got.ID != id || !got.Saved || !got.Confirmed || got.Facts != (task.Facts{Build: "build"}) || got.Policy.DefaultHarness != "h" || *got.Request.Model != "alias" || got.Request.Effort != nil {
		t.Fatal(got)
	}
	// A capture the wire cannot answer with is refused before it is promoted.
	broken := captured()
	broken.Selection.ModelID = strings.Repeat("m", 129)
	if !got.Valid(captured()) || got.Valid(broken) {
		t.Fatal("validity")
	}
	// The digest is that of the model question alone, in its own order.
	same, other := sending(), sending()
	same.Saved, same.Confirmed = false, false
	other.Requested = wire.ChatModelRequest{}
	submitted(t, owner, same)
	if owner.said.(service.SubmitCommand).Digest != got.Digest {
		t.Fatal("digest of the same question")
	}
	submitted(t, owner, other)
	if owner.said.(service.SubmitCommand).Digest == got.Digest {
		t.Fatal("digest of another question")
	}
}

func TestARefusedSendNamesItsReason(t *testing.T) {
	owner := &owned{sent: service.SubmitResult{Code: "CHATGPT_TASK_PREVIEW_EXPIRED", Dropped: true}}
	if answer := submitted(t, owner, sending()); answer.Started != nil || answer.Sent || !answer.Dropped || *answer.Code != "CHATGPT_TASK_PREVIEW_EXPIRED" {
		t.Fatal(answer)
	}
	unread := sending()
	unread.Policy.Harnesses = []wire.ChatHarnessPolicy{}
	owner.said = nil
	if out := call(t, owner, "submit", "send", unread); out.Status != "refused" || out.Code != "CHATGPT_CONVERSATION_REFUSED" || owner.said != nil {
		t.Fatal(out)
	}
}
