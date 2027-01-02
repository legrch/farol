package turn

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"google.golang.org/protobuf/proto"

	approvalcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/approval"
	consentcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/consent"
	selectioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	turncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/turn"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/account"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	modelclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/model"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestChatStartResolvesApprovesAndFollowsOnlyAfterACKAndSettlement(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "ordinary-start")
	wantSelection := wire.BrowserSelection{
		Provider:  "farol",
		Alias:     "chatgpt",
		AccountId: strings.Repeat("c", 64),
		ModelId:   "controlled-model",
		Effort:    "low",
		Mode:      "standard",
	}
	wantResolution := wire.BrowserResolution{
		RequestedAlias:    "chatgpt",
		RequestedExecutor: "browser",
		RequestedEffort:   "low",
		RequestedMode:     "standard",
		Resolved:          wantSelection,
		ConfigSHA256:      "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e",
		TranslationId:     "configured",
	}
	if started.Selection != wantSelection || started.Resolution != wantResolution || started.Required != (wire.BrowserRequiredControls{
		Model:  true,
		Effort: true,
		Mode:   true,
	}) {
		t.Fatal("start did not capture existing Go resolution and approved principal", started)
	}
	b := started.Handle.Binding
	if b.ProfileId != "profile" || b.BackendGeneration != "backend" || b.OwnerId != "owner" || b.SessionId != "session" || b.OperationId != "ordinary-start" || b.TaskEpoch != "1" || b.TurnGeneration != "1" || b.ParticipantId == b.OwnerId || f.count("admit") != 1 || f.count("enqueue") != 1 || f.effects() != [4]int{} {
		t.Fatal("start changed identity or dispatched before admission returned", started, f.effects())
	}
	first := f.owned(t, started.Handle)
	f.consents.capture(t, 0)
	if f.models.asked[0].approval.Revision != 1 {
		t.Fatal("ordinary admission lacks actual private approval")
	}
	chatStartAssertNoComputer(t, f)
	refuseFollow := func(operation string) {
		t.Helper()
		writes, effects, handles := len(f.records.entries), f.effects(), f.retained()
		out, err := f.create(ctx, operation, chatStartFollowInput(started, started.Handle))
		if err == nil || out != nil || len(f.records.entries) != writes || f.effects() != effects || f.retained() != handles {
			t.Fatal("premature Follow admitted/dispatched a successor", operation, out, err)
		}
	}
	refuseFollow("follow-before-send")
	first = f.prepare(t, started.Handle)
	if err := first.Send(ctx); err != nil || f.physical.sends != 1 || f.verifications != 1 {
		t.Fatal("approved first Send", err, f.effects())
	}
	for range 2 {
		if err := first.Observe(ctx, 10000); err != nil {
			t.Fatal("useful injected output", err)
		}
	}
	frames, err := first.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	useful := false
	for _, frame := range frames {
		if strings.Contains(string(frame.Data), "response.completed") {
			t.Fatal("partial output fabricated completion")
		}
		useful = useful || strings.Contains(string(frame.Data), "response.output_text.delta") && strings.Contains(string(frame.Data), "Useful before tool.")
	}
	if !useful {
		t.Fatal("first turn had no useful output before completion")
	}
	refuseFollow("follow-before-completion")
	for range 2 {
		if err := first.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	result, err := first.Result(ctx)
	if err != nil || result == nil || !result.Complete || result.Acknowledged || result.Outcome != "completed" || result.Text != "Useful before tool. Continued after read." || result.Requested != picked(t, wantSelection) {
		t.Fatal("useful first result", result, err)
	}
	refuseFollow("follow-before-ack")
	if err := first.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	refuseFollow("follow-before-settlement")
	if err := first.Observe(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	state := f.state(t, started.Handle)
	if !state.FollowReady || !state.DeliveryAcknowledged || !state.LifecycleSettled || !state.Released {
		t.Fatal("first turn not settled", state)
	}
	secondWire := f.follow(t, started, "ordinary-follow")
	second := f.prepare(t, secondWire)
	if len(f.consents.captured) != 1 {
		t.Fatal("Follow did not inherit the original approval")
	}
	old, next := first.Binding, second.Binding
	if old.ProfileID != next.ProfileID || old.BackendGeneration != next.BackendGeneration || old.OwnerID != next.OwnerID || old.SessionID != next.SessionID || old.TaskID != next.TaskID || old.TaskEpoch != next.TaskEpoch || old.ParticipantID != next.ParticipantID || old.TurnID == next.TurnID || next.OperationID != "ordinary-follow" || next.TurnGeneration != old.TurnGeneration+1 {
		t.Fatal("Follow replaced conversation identity", old, next)
	}
	if err := second.Send(ctx); err != nil {
		t.Fatal("inherited approval rejected matching Follow", err)
	}
	secondResult := finishTurn(t, second)
	if secondResult.ProviderConversationID != result.ProviderConversationID || secondResult.Text != result.Text || f.physical.sends != 2 || f.verifications != 2 || f.count("admit") != 2 {
		t.Fatal("Follow did not continue same conversation exactly once", secondResult, f.effects())
	}
	writes, effects := len(f.records.entries), f.effects()
	for _, h := range []held{first, second} {
		// A repeat answers the first Send's own result and asks nothing.
		if err := h.Send(ctx); err != nil || f.effects() != effects || len(f.records.entries) != writes {
			t.Fatal("completed turn sent twice", err)
		}
		chatStartAssertNoComputer(t, f)
	}
	if out, err := f.create(ctx, "branch-from-old-handle", chatStartFollowInput(started, started.Handle)); err == nil || out != nil {
		t.Fatal("old predecessor minted another successor", out, err)
	}
	retained, err := first.Result(ctx)
	if err != nil || retained.Text != result.Text || retained.ProviderConversationID != result.ProviderConversationID || !retained.Acknowledged || f.effects() != effects || len(f.records.entries) != writes {
		t.Fatal("history/replay changed first result or effects", retained, err)
	}
}

func TestChatStartResolvesConfiguredAliasAndEffortTranslation(t *testing.T) {
	f := newChatStartFixture(t)
	in := chatStartInput()
	alias, effort := "ordinary", "careful"
	in.Policy.Harnesses[0].DefaultModel = alias
	in.Policy.Harnesses[0].Models[0].Alias = alias
	in.Requested.Model, in.Requested.Effort = &alias, &effort
	in.Profiles[0].Efforts = append(in.Profiles[0].Efforts, wire.ChatModelEffort{
		Requested: effort,
		Resolved:  "low",
	})
	out, err := f.start(context.Background(), "translated-start", in)
	// Independent canonical bytes for this explicit injected policy fixture.
	digest := sha256.Sum256([]byte(`["farol-task-policy/1","browser",[["browser","ordinary",[["ordinary","controlled-model","low"]]]]]`))
	if err != nil || out == nil || out.Resolution.RequestedAlias != alias || out.Resolution.RequestedEffort != effort || out.Resolution.ConfigSHA256 != hex.EncodeToString(digest[:]) || out.Selection.Alias != "chatgpt" || out.Selection.Effort != "low" || out.Selection.ModelId != in.Profiles[0].ModelId || out.Resolution.Resolved != out.Selection || out.Required != in.Profiles[0].Required || f.count("admit") != 1 || f.effects() != [4]int{} {
		t.Fatal("configured alias/effort bypassed actual resolver", out, err)
	}
}

func TestChatStartCapturesDetachedSelectionAndPrivateApproval(t *testing.T) {
	f := newChatStartFixture(t)
	in := chatStartInput()
	out, err := f.start(context.Background(), "detached-start", in)
	if err != nil || out == nil {
		t.Fatal(out, err)
	}
	original := *out
	in.ConfirmedPrincipalKey, in.Observation.PrincipalKey = strings.Repeat("d", 64), strings.Repeat("d", 64)
	in.Policy.Harnesses[0].Models[0].Model = "changed-config"
	in.Profiles[0].ModelId = "changed-profile"
	*in.Requested.Effort = "high"
	out.Selection.AccountId, out.Selection.ModelId = strings.Repeat("d", 64), "changed-output"
	out.Resolution.Resolved = out.Selection
	out.Required.Model = false
	h := f.prepare(t, original.Handle)
	if err := h.Send(context.Background()); err != nil || f.physical.sends != 1 {
		t.Fatal("caller mutation changed captured approval/selection", err)
	}
	r := finishTurn(t, h)
	if r.Requested != picked(t, original.Selection) || r.Evidence.Resolution != publishedResolution(t, original.Resolution) {
		t.Fatal("admitted owner retained caller-owned metadata", r)
	}
	chatStartAssertNoComputer(t, f)
}

func TestChatStartRejectsAccountBeforeJournalAdmission(t *testing.T) {
	for _, fault := range []string{"stale", "expired", "future", "too-old", "wrong-principal", "unknown", "wrong-source", "missing-confirmation", "missing-observation", "invalid-expiry"} {
		t.Run(fault, func(t *testing.T) {
			f := newChatStartFixture(t)
			in := chatStartInput()
			switch fault {
			case "stale", "expired":
				f.clock.now = 100
			case "future":
				in.Observation.ObservedAtMillis = "2"
			case "too-old":
				f.clock.now, in.Observation.ExpiresAtMillis = 5002, "10000"
			case "wrong-principal":
				in.ConfirmedPrincipalKey = strings.Repeat("d", 64)
			case "unknown":
				in.Observation.State = "unknown"
			case "wrong-source":
				in.Observation.Source = "unqualified-source"
			case "missing-confirmation":
				in.ConfirmedPrincipalKey = ""
			case "missing-observation":
				in.Observation = wire.BrowserAccountObservation{}
			case "invalid-expiry":
				in.Observation.ExpiresAtMillis = "1"
			}
			out, err := f.start(context.Background(), "invalid-account", in)
			if err == nil || out != nil || len(f.records.entries) != 0 || f.retained() != 0 || f.effects() != [4]int{} {
				t.Fatal("unapproved account reached Chat admission/browser", out, err, f.effects())
			}
		})
	}
}

func TestChatStartRejectsModelMetadataBeforeJournalAdmission(t *testing.T) {
	for _, fault := range []string{"duplicate-harness", "duplicate-model", "duplicate-profile", "ambiguous-profile", "duplicate-effort", "unsupported-runtime", "unsupported-harness", "unsupported-effort", "wrong-mode", "connector", "missing-policy", "missing-profiles"} {
		t.Run(fault, func(t *testing.T) {
			f := newChatStartFixture(t)
			in := chatStartInput()
			switch fault {
			case "duplicate-harness":
				in.Policy.Harnesses = append(in.Policy.Harnesses, in.Policy.Harnesses[0])
			case "duplicate-model":
				h := &in.Policy.Harnesses[0]
				h.Models = append(h.Models, h.Models[0])
			case "duplicate-profile", "ambiguous-profile":
				p := in.Profiles[0]
				if fault == "ambiguous-profile" {
					p.Id = "another-profile"
				}
				in.Profiles = append(in.Profiles, p)
			case "duplicate-effort":
				in.Profiles[0].Efforts = append(in.Profiles[0].Efforts, in.Profiles[0].Efforts[0])
			case "unsupported-runtime":
				in.Policy.Harnesses[0].Models[0].Model = "unsupported"
			case "unsupported-harness":
				in.Profiles[0].Executor = "unsupported"
			case "unsupported-effort":
				*in.Requested.Effort = "ultra"
			case "wrong-mode":
				*in.Requested.Mode = "pro"
			case "connector":
				in.Profiles[0].Required.Connector = true
			case "missing-policy":
				in.Policy = wire.ChatModelPolicy{}
			case "missing-profiles":
				in.Profiles = nil
			}
			out, err := f.start(context.Background(), "invalid-model", in)
			if err == nil || out != nil || len(f.records.entries) != 0 || f.retained() != 0 || f.effects() != [4]int{} {
				t.Fatal("unsupported/duplicate metadata reached admission/browser", out, err, f.effects())
			}
		})
	}
}

func TestChatStartFinalAccountMismatchPreventsOriginalAndSuccessorSend(t *testing.T) {
	for _, running := range []string{"first", "follow"} {
		for _, fault := range []string{"principal", "unknown", "source", "expired-approval", "expired-observation"} {
			t.Run(running+"/"+fault, func(t *testing.T) {
				f := newChatStartFixture(t)
				started := f.startOrdinary(t, "account-start")
				target, sends := started.Handle, 0
				if running == "follow" {
					first := f.prepare(t, target)
					if err := first.Send(context.Background()); err != nil {
						t.Fatal(err)
					}
					finishTurn(t, first)
					target, sends = f.follow(t, started, "account-follow"), 1
				}
				h := f.prepare(t, target)
				f.verify = func() {
					switch fault {
					case "principal":
						f.physical.account.PrincipalKey = strings.Repeat("d", 64)
					case "unknown":
						f.physical.account.State = "unknown"
					case "source":
						f.physical.account.Source = "unqualified-source"
					case "expired-approval":
						f.clock.now = 100
					case "expired-observation":
						f.physical.account.ExpiresAtMillis = 1
					}
				}
				verifies := f.verifications
				if err := h.Send(context.Background()); err != nil {
					t.Fatal("known final refusal did not settle", err)
				}
				assertRefusedSend(t, f.chatFixture, h, h.Binding, sends)
				if f.verifications != verifies+1 || f.physical.sends != sends {
					t.Fatal("fresh account mismatch disclosed or verified twice", f.effects())
				}
				chatStartAssertNoComputer(t, f)
			})
		}
	}
}

func TestChatStartDuplicateOperationIncludingLostJournalOutcomeNeverCreatesSecondOwner(t *testing.T) {
	for _, lost := range []string{"", "admit", "enqueue"} {
		t.Run("lost-"+lost, func(t *testing.T) {
			f := newChatStartFixture(t)
			f.records.fail = lost
			first, err := f.start(context.Background(), "start-once", chatStartInput())
			if lost == "" && (err != nil || first == nil) || lost != "" && (err == nil || first != nil) {
				t.Fatal("start outcome was misclassified", first, err)
			}
			writes, handles := len(f.records.entries), f.retained()
			f.records.fail = ""
			for _, changed := range []bool{false, true} {
				in := chatStartInput()
				if changed {
					in.Prompt = "Replacement must not replay lost admission"
				}
				out, err := f.start(context.Background(), "start-once", in)
				if err == nil || out != nil || len(f.records.entries) != writes || f.retained() != handles || f.count("admit") != 1 || f.effects() != [4]int{} {
					t.Fatal("duplicate/unknown start minted another owner", out, err)
				}
			}
			if out, err := f.create(context.Background(), "start-once", chatInput(false)); err == nil || out != nil || len(f.records.entries) != writes || f.retained() != handles || f.effects() != [4]int{} {
				t.Fatal("legacy create bypassed consumed start operation", out, err)
			}
		})
	}
}

func TestChatStartCancelledAndCrossedCallsHaveNoEffects(t *testing.T) {
	for _, fault := range []string{"cancelled", "empty-operation", "empty-session", "empty-prompt"} {
		t.Run(fault, func(t *testing.T) {
			f := newChatStartFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			in, operation := chatStartInput(), "invalid-call"
			want := "invalid_ingress_request"
			switch fault {
			case "cancelled":
				cancel()
				want = "chat_start_invalid"
			case "empty-operation":
				operation = ""
			case "empty-session":
				in.SessionId = ""
			case "empty-prompt":
				in.Prompt = ""
			}
			out, err := f.callContext(ctx, t, "chat.conversation.start", operation, in)
			if err != nil || out == nil || out.Status != "refused" || out.Code != want || len(f.records.entries) != 0 || f.retained() != 0 || f.effects() != [4]int{} {
				t.Fatal("invalid call admitted/dispatched", out, err)
			}
		})
	}
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "crossed-start")
	writes := len(f.records.entries)
	if _, err := f.create(context.Background(), "crossed-session-follow", func() wire.ChatCreate {
		in := chatStartFollowInput(started, started.Handle)
		in.SessionId = "another-session"
		return in
	}()); err == nil || len(f.records.entries) != writes || f.effects() != [4]int{} {
		t.Fatal("crossed predecessor admitted", err)
	}
	h := f.prepare(t, started.Handle)
	if err := h.Send(context.Background()); err != nil || f.physical.sends != 1 {
		t.Fatal("a refused call withdrew another owner", err)
	}
}

func TestChatStartWireRouteReturnsChatStarted(t *testing.T) {
	f := newChatStartFixture(t)
	out, err := f.call(t, "chat.conversation.start", "wire-start", chatStartInput())
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("ChatStarted", out.Data) != nil {
		t.Fatal("start wire response", out, err)
	}
	var started wire.ChatStarted
	if err := json.Unmarshal(out.Data, &started); err != nil {
		t.Fatal(err)
	}
	if started.Selection.AccountId != chatStartInput().ConfirmedPrincipalKey || started.Resolution.Resolved != started.Selection || f.count("admit") != 1 || f.effects() != [4]int{} {
		t.Fatal("wire start lost capture or sent", started)
	}
}

func TestChatStartWireRejectsMissingAndCrossedEnvelopesBeforeEffects(t *testing.T) {
	for _, fault := range []string{"missing-operation", "null", "crossed-shape", "extra-authority"} {
		t.Run(fault, func(t *testing.T) {
			f := newChatStartFixture(t)
			operation := "wire-invalid"
			var body any = chatStartInput()
			switch fault {
			case "missing-operation":
				operation = ""
			case "null":
				body = nil
			case "crossed-shape":
				body = wire.ChatHandleRequest{HandleId: "unknown"}
			case "extra-authority":
				raw, _ := json.Marshal(body)
				var fields map[string]any
				if err := json.Unmarshal(raw, &fields); err != nil {
					t.Fatal(err)
				}
				fields["admission"] = wire.ComputerAuthorityPublication{}
				body = fields
			}
			out, err := f.call(t, "chat.conversation.start", operation, body)
			if err == nil && (out == nil || out.Status == "ok") || len(f.records.entries) != 0 || f.retained() != 0 || f.effects() != [4]int{} {
				t.Fatal("invalid/crossed wire envelope reached owner/browser", out, err)
			}
		})
	}
}

func TestChatStartCancellationPointsKeepTheirOrderAndClassification(t *testing.T) {
	var seen []string
	for n := 0; ; n++ {
		if n > 100 {
			t.Fatal("start never completed")
		}
		f := newChatStartFixture(t)
		out, err := f.callContext(&countdownContext{
			Context: context.Background(),
			left:    n,
		}, t, "chat.conversation.start", "sweep", chatStartInput())
		if err == nil && out != nil && out.Status == "ok" {
			break
		}
		if (out != nil && out.Status != "refused") || f.effects() != [4]int{} {
			t.Fatal("cancelled start published a handle or dispatched", n, out)
		}
		kind, said := "unknown", fmt.Sprint(err)
		if out != nil {
			kind, said = "refused", out.Code
		}
		if kind == "refused" && len(f.records.entries) != 0 {
			t.Fatal("cancellation after publication was reported as refused", n, err)
		}
		seen = append(seen, fmt.Sprintf("%s %s journal=%d", kind, said, len(f.records.entries)))
	}
	if got := strings.Join(seen, "\n"); got != chatStartCancellations {
		t.Fatalf("cancellation points changed:\n%s", got)
	}
}

// The first point is before the method began, the second at its beginning.
const chatStartCancellations = `refused chat_start_invalid journal=0
refused chat_start_invalid journal=0
unknown chat_ingress_refused journal=0
refused CHAT_ACCOUNT_APPROVAL_CANCELLED journal=0
refused CHAT_ACCOUNT_APPROVAL_CANCELLED journal=0
refused chat_start_model_capture_invalid journal=0
refused chat_start_model_capture_invalid journal=0
refused chat_start_model_capture_invalid journal=0
refused chat_start_model_capture_invalid journal=0
unknown chat_start_unconfirmed journal=0
unknown CHAT_LIFECYCLE_CANCELLED journal=0
unknown CHAT_LIFECYCLE_CANCELLED journal=0
unknown CHAT_LIFECYCLE_CANCELLED journal=0
unknown CHAT_LIFECYCLE_CANCELLED journal=1
unknown CHAT_LIFECYCLE_CANCELLED journal=1
unknown CHAT_LIFECYCLE_CANCELLED journal=1
unknown CHAT_LIFECYCLE_CANCELLED journal=2
unknown chat_start_unconfirmed journal=2`

func TestChatStartCancellationDuringAdmissionStaysUnconfirmed(t *testing.T) {
	f := newChatStartFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f.records.after = func(kind string) {
		if kind == "enqueue" {
			cancel()
		}
	}
	out, err := f.callContext(ctx, t, "chat.conversation.start", "cancelled-admission", chatStartInput())
	if out != nil || err == nil || f.retained() != 1 || f.effects() != [4]int{} {
		t.Fatal("cancellation after admission was not left unknown", out, err)
	}
}

func TestChatStartFollowCannotReplaceCapturedModelResolution(t *testing.T) {
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "model-original")
	first := f.prepare(t, started.Handle)
	if err := first.Send(context.Background()); err != nil {
		t.Fatal(err)
	}
	finishTurn(t, first)
	in := chatStartFollowInput(started, started.Handle)
	// The exact same model/controls can carry a different configuration witness.
	// Follow cannot silently replace the original owner's captured resolution.
	in.Resolution.ConfigSHA256 = strings.Repeat("d", 64)
	writes, effects := len(f.records.entries), f.effects()
	if out, err := f.create(context.Background(), "model-crossed-follow", in); err == nil || out != nil {
		t.Fatal("Follow admitted a changed original model resolution", out, err)
	}
	if len(f.records.entries) != writes || f.effects() != effects {
		t.Fatal("changed resolution published or dispatched", f.effects())
	}
}

func TestChatStartUsesModelsWithOriginalGrantAndFreshFollowObservation(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "model-capture-first")
	first := f.prepare(t, started.Handle)
	captured := f.consents.capture(t, 0)
	original, granted := f.models.asked[0].model.Resolved(), f.models.asked[0].approval
	pin := original.Pin()
	if pin.AccountID != started.Selection.AccountId || pin.Model != started.Selection.ModelId || pin.Effort != started.Selection.Effort || pin.Revision != started.Resolution.ConfigSHA256 || pin.CapabilityRevision != started.Resolution.TranslationId || pin.Epoch != 1 || pin.Route.Backend != "browser-chat" {
		t.Fatal("model policy lost original app/account mapping", pin)
	}
	if err := first.Send(ctx); err != nil {
		t.Fatal(err)
	}
	finishTurn(t, first)
	// The startup observation has expired. A new explicit turn uses newly
	// verified facts, while keeping the SAME private approval and model pin.
	f.clock.now = 200
	f.physical.account.ObservedAtMillis = 200
	f.physical.account.ExpiresAtMillis = 300
	secondWire := f.follow(t, started, "model-capture-follow")
	second := f.prepare(t, secondWire)
	if len(f.consents.captured) != 1 {
		t.Fatal("Follow replaced the original model and its approval")
	}
	if err := second.Send(ctx); err != nil || f.physical.sends != 2 {
		t.Fatal("fresh Follow observation falsely rejected", err, f.effects())
	}
	for _, later := range f.models.asked[1:] {
		if later.approval != granted || later.model.Resolved().Pin() != original.Pin() {
			t.Fatal("Follow renewed the approval or changed the model", later.approval)
		}
	}
	// A capture answers only its own approval and only while its pin still holds.
	if _, err := captured.Dispatch(consentcap.DispatchParams{
		Approval:    granted,
		Observation: f.models.asked[len(f.models.asked)-1].observation,
	}); err != nil {
		t.Fatal("Follow changed the startup capture", err)
	}
}

func TestChatBrowserModelFinalGateDoesNotRenewPerTurnObservation(t *testing.T) {
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "model-gate-wait")
	f.owned(t, started.Handle)
	m := f.consents.capture(t, 0)
	granted, observation := f.models.asked[0].approval, f.models.asked[0].observation
	check, err := m.Dispatch(consentcap.DispatchParams{
		Approval:    granted,
		Observation: observation,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.clock.now = observation.ExpiresAtMillis
	if err := check(); err == nil {
		t.Fatal("final gate wait renewed the original observation")
	}
	if f.effects() != [4]int{} {
		t.Fatal("model correlation performed browser effects")
	}
}

type unansweredStart struct {
	capabilityport.ModelResolver
	capabilityport.AccountOwners
	step string
}

func (u unansweredStart) Resolve(params capabilityport.ResolveParams) (*selection.Capture, error) {
	if u.step == "resolve" {
		return nil, nil
	}
	return u.ModelResolver.Resolve(capabilityport.ResolveParams{
		Policy:    params.Policy,
		Requested: params.Requested,
		Profiles:  params.Profiles,
		AccountID: params.AccountID,
	})
}
func (u unansweredStart) Open(params capabilityport.OpenParams) (capabilityport.AccountOwner, error) {
	return nil, nil
}

// Nothing was admitted, so the desktop must not be told the outcome is unknown.
func TestChatStartUnansweredPortIsRefusedAndSpendsTheOperation(t *testing.T) {
	for _, step := range []string{"resolve", "open"} {
		ports := unansweredStart{
			ModelResolver: selectioncap.New(),
			step:          step,
		}
		f := newChatStartFixture(t, func(d *turncap.Deps) { d.Resolver, d.Owners = ports, ports })
		out, err := f.call(t, "chat.conversation.start", "unanswered", chatStartInput())
		if err != nil || out == nil || out.Status != "refused" || out.Code != "chat_start_port_unanswered" || len(f.records.entries) != 0 || f.retained() != 0 || f.effects() != [4]int{} {
			t.Fatal(step, out, err)
		}
		if out, err := f.start(context.Background(), "unanswered", chatStartInput()); out != nil || err == nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("the refused start left its operation unspent", step, out, err)
		}
	}
}

// otherConsent is a start whose capture is not the one the adapter's consent
// makes.
type otherConsent struct {
	turncap.Consent
	captured capabilityport.CapturedModel
}

func (o otherConsent) Capture(context.Context, capabilityport.CaptureModelParams) (capabilityport.CapturedModel, error) {
	return o.captured, nil
}

// nilConsent answers the typed nil of the consent's own capture.
type nilConsent struct {
	turncap.Consent
}

func (n nilConsent) Capture(ctx context.Context, cmd capabilityport.CaptureModelParams) (capabilityport.CapturedModel, error) {
	captured, err := n.Consent.Capture(ctx, cmd)
	if err != nil {
		return nil, err
	}
	return reflect.Zero(reflect.TypeOf(captured)).Interface(), nil
}

func TestChatStartRefusesACaptureItsConsentDidNotMake(t *testing.T) {
	for name, other := range map[string]func(turncap.Consent) turncap.Consent{
		"foreign":   func(c turncap.Consent) turncap.Consent { return otherConsent{c, "another capability"} },
		"typed nil": func(c turncap.Consent) turncap.Consent { return nilConsent{c} },
	} {
		f := newChatStartFixture(t, func(d *turncap.Deps) { d.Consent = other(d.Consent) })
		out, err := f.start(context.Background(), "other-capture", chatStartInput())
		if out != nil || err == nil || err.Error() != "chat_account_authorization_invalid" || len(f.records.entries) != 0 || f.retained() != 0 || f.effects() != [4]int{} {
			t.Fatal(name, out, err)
		}
	}
}

// silentConsent answers a binding with neither a guard nor an error, which the
// consent capability never does.
type silentConsent struct {
	turncap.Consent
}

func (silentConsent) Bind(capabilityport.BindParams) (capabilityport.SendGuard, error) {
	return nil, nil
}

func TestChatStartRefusesAGuardItsConsentDidNotBuild(t *testing.T) {
	f := newChatStartFixture(t, func(d *turncap.Deps) { d.Consent = silentConsent{d.Consent} })
	out, err := f.start(context.Background(), "silent-binder", chatStartInput())
	if out != nil || err == nil || err.Error() != "chat_account_authorization_invalid" || len(f.records.entries) != 0 || f.retained() != 0 || f.effects() != [4]int{} {
		t.Fatal("a conversation was admitted without a guard", out, err, len(f.records.entries))
	}
}

// speechlessConsent makes no capture.
type speechlessConsent struct {
	turncap.Consent
}

func (speechlessConsent) Capture(context.Context, capabilityport.CaptureModelParams) (capabilityport.CapturedModel, error) {
	return nil, errors.New("chat_model_capture_invalid")
}

func TestChatStartWithoutACaptureIsRefusedBeforeAdmission(t *testing.T) {
	f := newChatStartFixture(t, func(d *turncap.Deps) { d.Consent = speechlessConsent{d.Consent} })
	out, err := f.call(t, "chat.conversation.start", "no-consent", chatStartInput())
	if err != nil || out == nil || out.Status != "refused" || out.Code != "chat_start_model_capture_invalid" || len(f.records.entries) != 0 || f.retained() != 0 || f.effects() != [4]int{} {
		t.Fatal(out, err)
	}
}

// A start that the full lifecycle queue refuses never produced a handle and
// leaves nothing behind.
func TestChatStartCapacityRefusalLeavesNoState(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	f.startOrdinary(t, "capacity-kept")
	// Fill the lifecycle queue. Enqueue refusals after admission still register a
	// handle, so every call counts toward the request limit.
	for n := 0; n < 1100; n++ {
		_, _ = f.create(ctx, fmt.Sprintf("fill-%d", n), chatInput(false))
	}
	handles, entries := f.retained(), len(f.records.entries)
	for n := range 5 {
		out, err := f.start(ctx, fmt.Sprintf("refused-start-%d", n), chatStartInput())
		if err == nil || out != nil || !errors.Is(err, domain.ErrTurnCapacity) || err.Error() != "CHAT_CAPACITY" {
			t.Fatal("full queue did not refuse the start with its capacity code", out, err)
		}
	}
	if f.retained() != handles || len(f.records.entries) != entries {
		t.Fatal("refused starts changed state", f.retained(), len(f.records.entries))
	}
}

// A lost journal outcome is not a refusal: a turn that may exist stays
// reachable, and one that was never registered is not.
func TestChatStartUnknownAdmissionKeepsItsRegisteredHandle(t *testing.T) {
	for lost, registered := range map[string]int{
		"admit":   0,
		"enqueue": 1,
	} {
		t.Run(lost, func(t *testing.T) {
			f := newChatStartFixture(t)
			f.records.fail = lost
			if out, err := f.start(context.Background(), "unknown-start", chatStartInput()); err == nil || out != nil {
				t.Fatal("lost journal outcome was admitted", out, err)
			}
			if f.retained() != registered {
				t.Fatal("registered handles", f.retained())
			}
		})
	}
}

func TestChatStartIndependentConversationsHaveTheirOwnTask(t *testing.T) {
	f := newChatStartFixture(t)
	first := f.startOrdinary(t, "independent-first").Handle.Binding
	second := f.startOrdinary(t, "independent-second").Handle.Binding
	if first.TaskId == second.TaskId || first.ParticipantId == second.ParticipantId {
		t.Fatal("independent starts shared a task owner")
	}
}

// The former 1,024-entry lifetime ledger refused work. Nothing is bounded by
// count now: 10,000 settled claims later every kind of admission still works.
func TestChatStartOutlivesFormerLifetimeAdmissionBudget(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "capacity-start")
	first := f.prepare(t, started.Handle)
	if err := first.Send(ctx); err != nil {
		t.Fatal(err)
	}
	finishTurn(t, first)
	target := f.prepare(t, f.follow(t, started, "capacity-follow"))
	invalid := chatStartInput()
	invalid.Profiles[0].Executor = "unsupported"
	_, baseline := f.start(ctx, "capacity-invalid-first", invalid)
	if baseline == nil || baseline.Error() == "chat_ingress_refused" {
		t.Fatal("invalid model was not admitted far enough to be refused for its model", baseline)
	}
	const claims = 10000
	for n := range claims {
		if out, err := f.start(ctx, fmt.Sprintf("capacity-invalid-%d", n), invalid); err == nil || out != nil || err.Error() != baseline.Error() {
			t.Fatal("claim past the former budget was not admitted like the first", n, out, err)
		}
	}
	for _, id := range []string{"capacity-invalid-0", fmt.Sprintf("capacity-invalid-%d", claims-1)} {
		if _, err := f.start(ctx, id, invalid); err == nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("settled claims were evicted", id, err)
		}
	}
	// A follow with an unknown predecessor is admitted and then refused for its
	// predecessor, not for the ledger.
	badPrevious := "missing-previous"
	legacy := chatInput(false)
	legacy.PreviousHandle = &badPrevious
	if out, err := f.create(ctx, "capacity-invalid-legacy", legacy); err == nil || out != nil || err.Error() != "chat_previous_handle_refused" {
		t.Fatal("legacy predecessor refusal changed", out, err)
	}
	late := f.startOrdinary(t, "capacity-late-start")
	if late.Handle.HandleId == started.Handle.HandleId {
		t.Fatal("late start reused an owner")
	}
	if err := target.Send(ctx); err != nil || f.physical.sends != 2 {
		t.Fatal("settled claims prevented a Send", err, f.effects())
	}
}

// watchedOwners are the real account owners. held tells whether an inspection of
// a grant is running, which is when the account gate of a start is held over the
// send guard.
type watchedOwners struct {
	held bool
}

func (w *watchedOwners) Open(params capabilityport.OpenParams) (capabilityport.AccountOwner, error) {
	real, err := approvalcap.Owners{}.Open(params)
	if err != nil {
		return nil, err
	}
	return watchedOwner{
		AccountOwner: real,
		owners:       w,
	}, nil
}

type watchedOwner struct {
	capabilityport.AccountOwner
	owners *watchedOwners
}

func (w watchedOwner) Approve(ctx context.Context, params capabilityport.ApproveParams) (capabilityport.AccountGrant, error) {
	grant, err := w.AccountOwner.Approve(ctx, params)
	if err != nil {
		return nil, err
	}
	return watchedGrant{
		AccountGrant: grant,
		owners:       w.owners,
	}, nil
}

type watchedGrant struct {
	capabilityport.AccountGrant
	owners *watchedOwners
}

func (w watchedGrant) WithCurrent(ctx context.Context, params capabilityport.WithCurrentParams, inspect func(account.Approval) error) error {
	return w.AccountGrant.WithCurrent(ctx, params, func(approval account.Approval) error {
		w.owners.held = true
		defer func() { w.owners.held = false }()
		return inspect(approval)
	})
}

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
	principal, chat := &watchedOwners{}, &waitingGate{}
	f := newChatStartFixtureGate(t, ctx, chat, func(d *turncap.Deps) {
		d.Owners = principal
	})
	// Only the observation of this dispatch expires at 50; the approval and the
	// captured observation stay valid until 100.
	f.verify = func() { f.physical.account.ExpiresAtMillis = 50 }
	started := f.startOrdinary(t, "gate-wait")
	h := f.prepare(t, started.Handle)
	waits := 0
	chat.waited = func() {
		if principal.held {
			waits++
			f.clock.now = 50
		}
	}
	if err := h.Send(ctx); err != nil {
		t.Fatal("known final refusal did not settle", err)
	}
	chat.waited = nil
	if waits != 1 {
		t.Fatal("the Chat gate was not entered under the account gate exactly once", waits)
	}
	assertRefusedSend(t, f.chatFixture, h, h.Binding, 0)
}

// refusingModels is the real model policy until it is told to refuse.
type refusingModels struct {
	calls  int
	refuse bool
}

func (m *refusingModels) Correlate(params clientport.CorrelateParams) (clientport.BrowserModel, error) {
	m.calls++
	if m.refuse {
		return nil, errors.New("controlled model refusal")
	}
	return modelclient.Client{}.Correlate(clientport.CorrelateParams{
		Capture:     params.Capture,
		Approval:    params.Approval,
		Observation: params.Observation,
		NowMillis:   params.NowMillis,
	})
}

// The start hands the captured model to the guard, and a follow-up turn keeps
// that guard.
func TestChatStartSendRechecksTheCapturedModelOnEveryTurn(t *testing.T) {
	for running, sends := range map[string]int{
		"first":  0,
		"follow": 1,
	} {
		t.Run(running, func(t *testing.T) {
			models := &refusingModels{}
			f := newChatStartFixture(t, func(d *turncap.Deps) { d.Consent = consentcap.New(models) })
			started := f.startOrdinary(t, "recheck-start")
			target := started.Handle
			if running == "follow" {
				first := f.prepare(t, target)
				if err := first.Send(context.Background()); err != nil {
					t.Fatal(err)
				}
				finishTurn(t, first)
				target = f.follow(t, started, "recheck-follow")
			}
			h := f.prepare(t, target)
			calls := models.calls
			models.refuse = true
			if err := h.Send(context.Background()); err != nil || models.calls != calls+1 {
				t.Fatal("Send skipped the captured model", err, models.calls)
			}
			assertRefusedSend(t, f.chatFixture, h, h.Binding, sends)
		})
	}
}

func TestChatStartConversationsDoNotShareACapture(t *testing.T) {
	f := newChatStartFixture(t)
	f.startOrdinary(t, "first-conversation")
	f.startOrdinary(t, "second-conversation")
	if f.consents.capture(t, 0) == f.consents.capture(t, 1) {
		t.Fatal("two conversations share a capture")
	}
}

// The wire arrays are mapped before the turns' owner is asked, so what they are
// refused for spends no operation.
func TestChatStartRefusedForItsPolicySpendsNoOperation(t *testing.T) {
	f := newChatStartFixture(t)
	in := chatStartInput()
	in.Policy.Harnesses = append(in.Policy.Harnesses, in.Policy.Harnesses[0])
	out, err := f.call(t, "chat.conversation.start", "operation", in)
	if err != nil || out == nil || out.Status != "refused" || out.Code != "chat_start_selection_invalid" || len(f.records.entries) != 0 {
		t.Fatal(out, err)
	}
	f.startOrdinary(t, "operation")
}

func TestStartAnswersTheExactJSON(t *testing.T) {
	f := newChatStartFixture(t)
	out, err := f.call(t, "chat.conversation.start", "exact-start", chatStartInput())
	got := decoded[wire.ChatStarted](t, out, err)
	b := got.Handle.Binding
	picked := `{"provider":"farol","alias":"chatgpt","accountId":"` + strings.Repeat("c", 64) + `","modelId":"controlled-model","effort":"low","mode":"standard","connectorId":"","connectorGrantId":"","toolsEnabled":false}`
	want := `{"handle":{"handleId":"` + got.Handle.HandleId + `","binding":{"profileId":"profile","backendGeneration":"backend","ownerId":"owner","sessionId":"session","taskId":"` + b.TaskId + `","taskEpoch":"1","participantId":"` + b.ParticipantId + `","turnId":"` + b.TurnId + `","operationId":"exact-start","turnGeneration":"1"}},"selection":` + picked +
		`,"resolution":{"requestedAlias":"chatgpt","requestedExecutor":"browser","requestedEffort":"low","requestedMode":"standard","configSHA256":"5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e","translationId":"configured","resolved":` + picked + `},"required":{"model":true,"effort":true,"mode":true,"connector":false}}`
	if string(out.Data) != want {
		t.Fatal(string(out.Data))
	}
}

// Every start that was ever claimed stays refused, however many followed it.
func TestChatStartReusedOperationStaysRefusedAfterLifetimeBudgetWouldHaveBeenSpent(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "lost-reply-start")
	invalid := chatStartInput()
	invalid.Profiles[0].Executor = "unsupported"
	for n := range 1500 {
		if _, err := f.start(ctx, fmt.Sprintf("later-%d", n), invalid); err == nil {
			t.Fatal("invalid model admitted")
		}
	}
	handles, entries, effects := f.retained(), len(f.records.entries), f.effects()
	for _, id := range []string{"lost-reply-start", "later-0", "later-1499"} {
		if out, err := f.start(ctx, id, chatStartInput()); err == nil || out != nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("reused operation ID admitted", id, out, err)
		}
		if out, err := f.create(ctx, id, chatStartFollowInput(started, started.Handle)); err == nil || out != nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("reused operation ID admitted by create", id, out, err)
		}
	}
	if f.retained() != handles || len(f.records.entries) != entries || f.effects() != effects {
		t.Fatal("refused reuse minted work", f.effects())
	}
}

// The resolution of a start is of the captured selection, whatever the capture's
// own resolution says it resolved.
func TestAStartedTurnKeepsEveryCapturedValue(t *testing.T) {
	capture := selection.Capture{
		Selection: selection.Selection{
			Provider:         "provider",
			Alias:            "alias",
			AccountID:        "account",
			ModelID:          "model",
			Effort:           "effort",
			Mode:             "mode",
			ToolsEnabled:     true,
			ConnectorID:      "connector",
			ConnectorGrantID: "grant",
		},
		Resolution: selection.ModelResolution{
			RequestedAlias:    "requested-alias",
			RequestedExecutor: "executor",
			RequestedEffort:   "requested-effort",
			RequestedMode:     "requested-mode",
			ConfigSHA256:      "config",
			TranslationID:     "translation",
		},
		Required: selection.RequiredControls{
			Model: true,
			Mode:  true,
		},
	}
	running := &chatv1.TurnHandle{HandleId: "handle"}
	want := &chatv1.TurnSelection{
		Provider:         "provider",
		Alias:            "alias",
		AccountId:        "account",
		ModelId:          "model",
		Effort:           "effort",
		Mode:             "mode",
		ToolsEnabled:     true,
		ConnectorId:      "connector",
		ConnectorGrantId: "grant",
	}
	got := Started(running, capture)
	if !proto.Equal(got, &chatv1.TurnStarted{
		Handle:    running,
		Selection: want,
		Required: &chatv1.TurnControls{
			Model: true,
			Mode:  true,
		},
		Resolution: &chatv1.TurnResolution{
			RequestedAlias:    "requested-alias",
			RequestedExecutor: "executor",
			RequestedEffort:   "requested-effort",
			RequestedMode:     "requested-mode",
			Resolved:          want,
			ConfigSha256:      "config",
			TranslationId:     "translation",
		},
	}) {
		t.Fatal(got)
	}
}
