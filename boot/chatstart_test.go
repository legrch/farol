package boot

// Pure composition evidence: the actual Go model resolver, private account
// approval, Chat lifecycle, browser adapter and result store run. Journal
// publication and browser Exchange are injected. These metadata/observation
// fixtures prove no provider, native host, filesystem or installed app behavior.
// No Computer owner, authority, read intent or admission factory is constructed.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	conversation "github.com/legrch/farol/modules/chat/contracts/conversation"
	"github.com/legrch/farol/transport/desktop"
)

type chatStartFixture struct {
	*chatComputerFixture
	clock         *accountSendClock
	verifications int
	verify        func()
}

func newChatStartFixture(t *testing.T) *chatStartFixture {
	t.Helper()
	f := &chatStartFixture{chatComputerFixture: newChatComputerFixture(t), clock: &accountSendClock{now: 1}}
	f.ingress.accountClock = f.clock
	f.physical.account = accountSendSnapshot()
	f.physical.verifyHook = func() {
		f.verifications++
		if f.verify != nil {
			f.verify()
		}
	}
	return f
}

func chatStartInput() wire.ChatStart {
	// Use only the existing policy/profile data factory. The empty admission is
	// never passed to production, reconstructed, admitted or promoted.
	model := readSelectionInput(wire.ChatComputerAdmissionResponse{})
	observed := accountSendSnapshot()
	return wire.ChatStart{SessionId: "session", Prompt: "Controlled ordinary first turn", Policy: model.Policy, Profiles: model.Profiles, Requested: model.Requested, ConfirmedPrincipalKey: observed.PrincipalKey,
		Observation: wire.BrowserAccountObservation{State: observed.State, Source: observed.Source, PrincipalKey: observed.PrincipalKey, ObservedAtMillis: desktop.Decimal(observed.ObservedAtMillis), ExpiresAtMillis: desktop.Decimal(observed.ExpiresAtMillis)}}
}

func (f *chatStartFixture) effects() [4]int {
	return [4]int{f.physical.prepares, f.verifications, f.physical.sends, f.physical.observes}
}

func (f *chatStartFixture) startOrdinary(t *testing.T, operation string) wire.ChatStarted {
	t.Helper()
	out, err := f.ingress.start(context.Background(), operation, chatStartInput())
	if err != nil || out == nil || desktop.ValidateValue("ChatStarted", out) != nil {
		t.Fatal("compound ordinary start", out, err)
	}
	return *out
}

func (f *chatStartFixture) owned(t *testing.T, h wire.ChatHandle) chatHandle {
	t.Helper()
	actual, err := f.ingress.get(h.HandleId)
	if err != nil || chatWireHandle(actual) != h {
		t.Fatal("exact retained owner", actual, err)
	}
	return actual
}

func (f *chatStartFixture) prepare(t *testing.T, h wire.ChatHandle) chatHandle {
	t.Helper()
	actual := f.owned(t, h)
	p, err := f.ingress.facade.PrepareNext(context.Background(), 10000)
	if err != nil || p == nil || p.Binding != actual.binding {
		t.Fatal("prepare original owner", p, err)
	}
	return actual
}

func chatStartFollowInput(started wire.ChatStarted, previous wire.ChatHandle) wire.ChatCreate {
	return wire.ChatCreate{SessionId: previous.Binding.SessionId, PreviousHandle: &previous.HandleId, Prompt: "Controlled ordinary follow-up", Required: started.Required, Selection: started.Selection, Resolution: started.Resolution}
}

func (f *chatStartFixture) follow(t *testing.T, started wire.ChatStarted, operation string) wire.ChatHandle {
	t.Helper()
	h, err := f.ingress.create(context.Background(), operation, chatStartFollowInput(started, started.Handle))
	if err != nil || h == nil {
		t.Fatal("follow admitted through existing create", h, err)
	}
	return *h
}

func chatStartAssertNoComputer(t *testing.T, f *chatStartFixture, h chatHandle) {
	t.Helper()
	for _, kind := range []string{"promote-conversation", "request-computer", "resolve-computer"} {
		if f.count(kind) != 0 {
			t.Fatal("ordinary startup used a Computer/read-intent transition", kind)
		}
	}
	if _, err := h.handle.ComputerContext(context.Background()); err == nil {
		t.Fatal("ordinary tool-disabled turn exposed Computer context")
	}
}

func TestChatStartResolvesApprovesAndFollowsOnlyAfterACKAndSettlement(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "ordinary-start")
	wantSelection := wire.BrowserSelection{Provider: "farol", Alias: "chatgpt", AccountId: strings.Repeat("c", 64), ModelId: "controlled-model", Effort: "low", Mode: "standard"}
	wantResolution := wire.BrowserResolution{RequestedAlias: "chatgpt", RequestedExecutor: "browser", RequestedEffort: "low", RequestedMode: "standard", Resolved: wantSelection, ConfigSHA256: "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e", TranslationId: "configured"}
	if started.Selection != wantSelection || started.Resolution != wantResolution || started.Required != (wire.BrowserRequiredControls{Model: true, Effort: true, Mode: true}) {
		t.Fatal("start did not capture existing Go resolution and approved principal", started)
	}
	b := started.Handle.Binding
	if b.ProfileId != "profile" || b.BackendGeneration != "backend" || b.OwnerId != "owner" || b.SessionId != "session" || b.OperationId != "ordinary-start" || b.TaskEpoch != "1" || b.TurnGeneration != "1" || b.ParticipantId == b.OwnerId || f.count("admit") != 1 || f.count("enqueue") != 1 || f.effects() != [4]int{} {
		t.Fatal("start changed identity or dispatched before admission returned", started, f.effects())
	}
	first := f.owned(t, started.Handle)
	if first.accountOwner == nil {
		t.Fatal("ordinary admission did not retain private account service")
	}
	if revision, err := first.accountOwner.Revision(ctx); err != nil || revision != 1 {
		t.Fatal("ordinary admission lacks actual private approval", revision, err)
	}
	chatStartAssertNoComputer(t, f, first)
	refuseFollow := func(operation string) {
		t.Helper()
		writes, effects, handles := len(f.journal.entries), f.effects(), len(f.ingress.handles)
		out, err := f.ingress.create(ctx, operation, chatStartFollowInput(started, started.Handle))
		if err == nil || out != nil || len(f.journal.entries) != writes || f.effects() != effects || len(f.ingress.handles) != handles {
			t.Fatal("premature Follow admitted/dispatched a successor", operation, out, err)
		}
	}
	refuseFollow("follow-before-send")
	first = f.prepare(t, started.Handle)
	if err := first.send(ctx, 10000); err != nil || f.physical.sends != 1 || f.verifications != 1 {
		t.Fatal("approved first Send", err, f.effects())
	}
	for range 2 {
		if err := first.handle.Observe(ctx, 10000); err != nil {
			t.Fatal("useful injected output", err)
		}
	}
	frames, err := first.handle.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	useful := false
	for _, frame := range frames {
		if frame.Type == "response.completed" {
			t.Fatal("partial output fabricated completion")
		}
		useful = useful || frame.Type == "response.output_text.delta" && strings.Contains(string(frame.JSON), "Useful before tool.")
	}
	if !useful {
		t.Fatal("first turn had no useful output before completion")
	}
	refuseFollow("follow-before-completion")
	for range 2 {
		if err := first.handle.Observe(ctx, 10000); err != nil {
			t.Fatal(err)
		}
	}
	result, err := first.handle.Result(ctx)
	if err != nil || result == nil || !result.Complete || result.Acknowledged || result.Outcome != "completed" || result.Text != "Useful before tool. Continued after read." || result.Requested != chatSelection(wantSelection) {
		t.Fatal("useful first result", result, err)
	}
	refuseFollow("follow-before-ack")
	if err := first.handle.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	refuseFollow("follow-before-settlement")
	if err := first.handle.Observe(ctx, 10000); err != nil {
		t.Fatal(err)
	}
	state := readChatStateFixture(t, f.ingress, started.Handle)
	if !state.FollowReady || !state.DeliveryAcknowledged || !state.LifecycleSettled || !state.Released {
		t.Fatal("first turn not settled", state)
	}
	secondWire := f.follow(t, started, "ordinary-follow")
	second := f.prepare(t, secondWire)
	if second.accountOwner != first.accountOwner {
		t.Fatal("Follow did not inherit original account service")
	}
	old, next := first.binding, second.binding
	if old.ProfileID != next.ProfileID || old.BackendGeneration != next.BackendGeneration || old.OwnerID != next.OwnerID || old.SessionID != next.SessionID || old.TaskID != next.TaskID || old.TaskEpoch != next.TaskEpoch || old.ParticipantID != next.ParticipantID || old.TurnID == next.TurnID || next.OperationID != "ordinary-follow" || next.TurnGeneration != old.TurnGeneration+1 {
		t.Fatal("Follow replaced conversation identity", old, next)
	}
	if err := second.send(ctx, 10000); err != nil {
		t.Fatal("inherited approval rejected matching Follow", err)
	}
	secondResult := chatAccountAuthorizationFinish(t, second.handle)
	if secondResult.ConversationID != result.ConversationID || secondResult.Text != result.Text || f.physical.sends != 2 || f.verifications != 2 || f.count("admit") != 2 {
		t.Fatal("Follow did not continue same conversation exactly once", secondResult, f.effects())
	}
	writes, effects := len(f.journal.entries), f.effects()
	for _, h := range []chatHandle{first, second} {
		if err := h.send(ctx, 10000); err == nil {
			t.Fatal("completed turn sent twice")
		}
		chatStartAssertNoComputer(t, f, h)
	}
	if out, err := f.ingress.create(ctx, "branch-from-old-handle", chatStartFollowInput(started, started.Handle)); err == nil || out != nil {
		t.Fatal("old predecessor minted another successor", out, err)
	}
	retained, err := first.handle.Result(ctx)
	if err != nil || retained.Text != result.Text || retained.ConversationID != result.ConversationID || !retained.Acknowledged || f.effects() != effects || len(f.journal.entries) != writes {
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
	in.Profiles[0].Efforts = append(in.Profiles[0].Efforts, wire.ChatModelEffort{Requested: effort, Resolved: "low"})
	out, err := f.ingress.start(context.Background(), "translated-start", in)
	// Independent canonical bytes for this explicit injected policy fixture.
	digest := sha256.Sum256([]byte(`["farol-task-policy/1","browser",[["browser","ordinary",[["ordinary","controlled-model","low"]]]]]`))
	if err != nil || out == nil || out.Resolution.RequestedAlias != alias || out.Resolution.RequestedEffort != effort || out.Resolution.ConfigSHA256 != hex.EncodeToString(digest[:]) || out.Selection.Alias != "chatgpt" || out.Selection.Effort != "low" || out.Selection.ModelId != in.Profiles[0].ModelId || out.Resolution.Resolved != out.Selection || out.Required != in.Profiles[0].Required || f.count("admit") != 1 || f.effects() != [4]int{} {
		t.Fatal("configured alias/effort bypassed actual resolver", out, err)
	}
}

func TestChatStartCapturesDetachedSelectionAndPrivateApproval(t *testing.T) {
	f := newChatStartFixture(t)
	in := chatStartInput()
	out, err := f.ingress.start(context.Background(), "detached-start", in)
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
	if err := h.send(context.Background(), 10000); err != nil || f.physical.sends != 1 {
		t.Fatal("caller mutation changed captured approval/selection", err)
	}
	r := chatAccountAuthorizationFinish(t, h.handle)
	if r.Requested != chatSelection(original.Selection) || r.Evidence.Resolution != chatResolution(original.Resolution) {
		t.Fatal("admitted owner retained caller-owned metadata", r)
	}
	chatStartAssertNoComputer(t, f, h)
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
			out, err := f.ingress.start(context.Background(), "invalid-account", in)
			if err == nil || out != nil || len(f.journal.entries) != 0 || len(f.ingress.handles) != 0 || f.effects() != [4]int{} {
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
			out, err := f.ingress.start(context.Background(), "invalid-model", in)
			if err == nil || out != nil || len(f.journal.entries) != 0 || len(f.ingress.handles) != 0 || f.effects() != [4]int{} {
				t.Fatal("unsupported/duplicate metadata reached admission/browser", out, err, f.effects())
			}
		})
	}
}

func TestChatStartFinalAccountMismatchPreventsOriginalAndSuccessorSend(t *testing.T) {
	for _, turn := range []string{"first", "follow"} {
		for _, fault := range []string{"principal", "unknown", "source", "expired-approval", "expired-observation"} {
			t.Run(turn+"/"+fault, func(t *testing.T) {
				f := newChatStartFixture(t)
				started := f.startOrdinary(t, "account-start")
				target, sends := started.Handle, 0
				if turn == "follow" {
					first := f.prepare(t, target)
					if err := first.send(context.Background(), 10000); err != nil {
						t.Fatal(err)
					}
					chatAccountAuthorizationFinish(t, first.handle)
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
				if err := h.send(context.Background(), 10000); err != nil {
					t.Fatal("known final refusal did not settle", err)
				}
				chatAccountAuthorizationRefused(t, f.chatComputerFixture, h.handle, h.binding, sends)
				if f.verifications != verifies+1 || f.physical.sends != sends {
					t.Fatal("fresh account mismatch disclosed or verified twice", f.effects())
				}
				chatStartAssertNoComputer(t, f, h)
			})
		}
	}
}

func TestChatStartRevokeAnyHandleHasNoBrowserIOAndPreventsSend(t *testing.T) {
	for _, revokeVia := range []string{"first-before-send", "first-after-follow", "successor"} {
		t.Run(revokeVia, func(t *testing.T) {
			ctx := context.Background()
			f := newChatStartFixture(t)
			started := f.startOrdinary(t, "revoke-start")
			first := f.prepare(t, started.Handle)
			target, selected, sends := first, started.Handle, 0
			if revokeVia != "first-before-send" {
				if err := first.send(ctx, 10000); err != nil {
					t.Fatal(err)
				}
				chatAccountAuthorizationFinish(t, first.handle)
				next := f.follow(t, started, "revoke-follow")
				target, sends = f.prepare(t, next), 1
				if revokeVia == "successor" {
					selected = next
				}
			}
			before := f.effects()
			if err := f.ingress.revokeAccount(ctx, "revoke-account", wire.ChatHandleRequest{HandleId: selected.HandleId}); err != nil || f.effects() != before {
				t.Fatal("account revoke failed or performed browser IO", err, f.effects())
			}
			if err := target.send(ctx, 10000); err != nil {
				t.Fatal("revoked approval did not settle known not-sent result", err)
			}
			chatAccountAuthorizationRefused(t, f.chatComputerFixture, target.handle, target.binding, sends)
			if f.physical.prepares != before[0] || f.verifications != before[1]+1 || f.physical.sends != before[2] || f.physical.observes != before[3] {
				t.Fatal("revoked disclosure performed effects beyond final verification", f.effects())
			}
			writes, effects := len(f.journal.entries), f.effects()
			if target.id != first.id {
				if err := first.send(ctx, 10000); err == nil || f.effects() != effects || len(f.journal.entries) != writes {
					t.Fatal("revocation through successor restored first Send", err)
				}
			}
			if f.physical.sends != sends {
				t.Fatal("revocation added effective Send")
			}
		})
	}
}

func TestChatStartRevocationCannotCrossIndependentOwners(t *testing.T) {
	f := newChatStartFixture(t)
	f.physical.distinctViews = true
	first := f.startOrdinary(t, "independent-first")
	second := f.startOrdinary(t, "independent-second")
	if first.Handle.Binding.TaskId == second.Handle.Binding.TaskId || first.Handle.Binding.ParticipantId == second.Handle.Binding.ParticipantId {
		t.Fatal("independent starts shared a task owner")
	}
	firstOwned := f.prepare(t, first.Handle)
	if err := f.ingress.revokeAccount(context.Background(), "revoke-first", wire.ChatHandleRequest{HandleId: first.Handle.HandleId}); err != nil {
		t.Fatal(err)
	}
	if err := firstOwned.send(context.Background(), 10000); err != nil || f.effects() != [4]int{1, 1, 0, 0} {
		t.Fatal("revoked original disclosed prompt", err, f.effects())
	}
	chatAccountAuthorizationRefused(t, f.chatComputerFixture, firstOwned.handle, firstOwned.binding, 0)
	secondOwned := f.prepare(t, second.Handle)
	if err := secondOwned.send(context.Background(), 10000); err != nil || f.physical.sends != 1 {
		t.Fatal("another conversation inherited foreign revocation", err)
	}
}

// The former 1,024-entry lifetime ledger refused work and then needed a
// reserved slot for withdrawal. Nothing is bounded by count now: 10,000 settled
// claims later every kind of admission still works and withdrawal is unchanged.
func TestChatStartOutlivesFormerLifetimeAdmissionBudget(t *testing.T) {
	for _, via := range []string{"original", "successor"} {
		t.Run(via, func(t *testing.T) {
			ctx := context.Background()
			f := newChatStartFixture(t)
			started := f.startOrdinary(t, "capacity-start")
			first := f.prepare(t, started.Handle)
			if err := first.send(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			chatAccountAuthorizationFinish(t, first.handle)
			next := f.follow(t, started, "capacity-follow")
			target := f.prepare(t, next)
			selected := started.Handle
			if via == "successor" {
				selected = next
			}
			invalid := chatStartInput()
			invalid.Profiles[0].Executor = "unsupported"
			_, refusal := f.ingress.start(ctx, "capacity-invalid-first", invalid)
			if refusal == nil || refusal.Error() == "chat_ingress_refused" {
				t.Fatal("invalid model was not admitted far enough to be refused for its model", refusal)
			}
			const claims = 10000
			for n := range claims {
				if out, err := f.ingress.start(ctx, fmt.Sprintf("capacity-invalid-%d", n), invalid); err == nil || out != nil || err.Error() != refusal.Error() {
					t.Fatal("claim past the former budget was not admitted like the first", n, out, err)
				}
			}
			if f.ingress.used.Len() < claims {
				t.Fatal("settled claims were evicted", f.ingress.used.Len())
			}
			// A legacy follow with an unknown predecessor is admitted and then
			// refused for its predecessor, not for the ledger.
			badPrevious := "missing-previous"
			legacy := chatComputerInput(false)
			legacy.PreviousHandle = &badPrevious
			if out, err := f.ingress.create(ctx, "capacity-invalid-legacy", legacy); err == nil || out != nil || err.Error() != "chat_previous_handle_refused" {
				t.Fatal("legacy predecessor refusal changed", out, err)
			}
			late := f.startOrdinary(t, "capacity-late-start")
			if late.Handle.HandleId == started.Handle.HandleId {
				t.Fatal("late start reused an owner")
			}
			before := f.effects()
			request := wire.ChatHandleRequest{HandleId: selected.HandleId}
			if err := f.ingress.revokeAccount(ctx, "capacity-withdraw", request); err != nil || f.effects() != before {
				t.Fatal("settled claims prevented withdrawal", err, f.effects())
			}
			if err := f.ingress.revokeAccount(ctx, "capacity-withdraw", request); err == nil {
				t.Fatal("duplicate withdrawal operation accepted")
			}
			if err := f.ingress.revokeAccount(ctx, "capacity-withdraw-again", request); err == nil || err.Error() != readAccountRefusal("chat_account_revoke_refused").Error() {
				t.Fatal("second revoke attempt for one account owner was admitted", err)
			}
			if err := target.send(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			chatAccountAuthorizationRefused(t, f.chatComputerFixture, target.handle, target.binding, 1)
			if f.physical.sends != before[2] {
				t.Fatal("withdrawal disclosed", f.effects())
			}
		})
	}
}

// A used ID is refused for the whole lifetime: a successful start whose reply
// was lost cannot be admitted again, however many operations came after it.
func TestChatStartReusedOperationStaysRefusedAfterLifetimeBudgetWouldHaveBeenSpent(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "lost-reply-start")
	invalid := chatStartInput()
	invalid.Profiles[0].Executor = "unsupported"
	for n := range 1500 {
		if _, err := f.ingress.start(ctx, fmt.Sprintf("later-%d", n), invalid); err == nil {
			t.Fatal("invalid model admitted")
		}
	}
	handles, entries, effects := len(f.ingress.handles), len(f.journal.entries), f.effects()
	for _, id := range []string{"lost-reply-start", "later-0", "later-1499"} {
		if out, err := f.ingress.start(ctx, id, chatStartInput()); err == nil || out != nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("reused operation ID admitted", id, out, err)
		}
		if out, err := f.ingress.create(ctx, id, chatStartFollowInput(started, started.Handle)); err == nil || out != nil || err.Error() != "chat_ingress_refused" {
			t.Fatal("reused operation ID admitted by create", id, out, err)
		}
	}
	if len(f.ingress.handles) != handles || len(f.journal.entries) != entries || f.effects() != effects {
		t.Fatal("refused reuse minted work", f.effects())
	}
}

// Each admitted account owner has one revoke attempt, whatever its history.
func TestChatStartRevokeMarkerAllowsExactlyOneAttemptPerAccountOwner(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "marker-start")
	other := f.startOrdinary(t, "marker-other")
	request := wire.ChatHandleRequest{HandleId: started.Handle.HandleId}
	if err := f.ingress.revokeAccount(ctx, "", request); err == nil {
		t.Fatal("empty operation ID admitted")
	}
	if err := f.ingress.revokeAccount(ctx, "marker-revoke", request); err != nil {
		t.Fatal(err)
	}
	if err := f.ingress.revokeAccount(ctx, "marker-revoke-again", request); err == nil {
		t.Fatal("second revoke attempt admitted for one account owner")
	}
	if err := f.ingress.revokeAccount(ctx, "marker-revoke-other", wire.ChatHandleRequest{HandleId: other.Handle.HandleId}); err != nil {
		t.Fatal("another account owner lost its revoke attempt", err)
	}
}

// A start the lifecycle queue refuses for capacity never produced a handle, so
// nothing could ever consume a revoke marker for it. A refused start therefore
// leaves no revoke state at all: with no lifetime cap, per-start markers would
// otherwise pile up, one per refusal.
func TestChatStartCapacityRefusalLeavesNoRevokeState(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "marker-kept")
	// Fill the lifecycle queue. Enqueue refusals after admission still register a
	// handle, so every call counts toward the request limit.
	for n := 0; n < 1100; n++ {
		_, _ = f.ingress.create(ctx, fmt.Sprintf("fill-%d", n), chatComputerInput(false))
	}
	handles, entries := len(f.ingress.handles), len(f.journal.entries)
	for n := range 5 {
		out, err := f.ingress.start(ctx, fmt.Sprintf("refused-start-%d", n), chatStartInput())
		var failure *conversation.Failure
		if err == nil || out != nil || !errors.As(err, &failure) || failure.Code != "CHAT_CAPACITY" {
			t.Fatal("full queue did not refuse the start with its capacity code", out, err)
		}
	}
	if len(f.ingress.revoked) != 0 || len(f.ingress.handles) != handles || len(f.journal.entries) != entries {
		t.Fatal("refused starts left revoke state or changed state", len(f.ingress.revoked), len(f.ingress.handles), len(f.journal.entries))
	}
	request := wire.ChatHandleRequest{HandleId: started.Handle.HandleId}
	if err := f.ingress.revokeAccount(ctx, "marker-kept-revoke", request); err != nil {
		t.Fatal("admitted account lost its revoke attempt", err)
	}
	if err := f.ingress.revokeAccount(ctx, "marker-kept-again", request); err == nil || len(f.ingress.revoked) != 1 {
		t.Fatal("admitted account got a second revoke attempt", err)
	}
}

// A lost journal outcome is not a refusal: when the handle was registered the
// admission may exist, and its account keeps exactly one revoke attempt. When no
// handle was registered there is nothing to revoke and no state is kept.
func TestChatStartUnknownAdmissionKeepsOneRevokeAttemptPerRegisteredHandle(t *testing.T) {
	for _, lost := range []string{"admit", "enqueue"} {
		t.Run(lost, func(t *testing.T) {
			ctx := context.Background()
			f := newChatStartFixture(t)
			f.journal.fail = lost
			out, err := f.ingress.start(ctx, "unknown-start", chatStartInput())
			if err == nil || out != nil {
				t.Fatal("lost journal outcome was admitted", out, err)
			}
			if len(f.ingress.revoked) != 0 {
				t.Fatal("start left revoke state before any revoke", len(f.ingress.revoked))
			}
			f.journal.fail = ""
			for id := range f.ingress.handles {
				request := wire.ChatHandleRequest{HandleId: id}
				if err := f.ingress.revokeAccount(ctx, "unknown-revoke", request); err != nil {
					t.Fatal("registered handle of an unknown start lost its revoke attempt", err)
				}
				if err := f.ingress.revokeAccount(ctx, "unknown-revoke-again", request); err == nil {
					t.Fatal("second revoke attempt admitted")
				}
			}
			if lost == "admit" && len(f.ingress.handles) != 0 {
				t.Fatal("lost admit registered a handle", len(f.ingress.handles))
			}
			if lost == "enqueue" && len(f.ingress.handles) != 1 {
				t.Fatal("lost enqueue did not register its handle", len(f.ingress.handles))
			}
		})
	}
}

func TestChatStartDuplicateOperationIncludingLostJournalOutcomeNeverCreatesSecondOwner(t *testing.T) {
	for _, lost := range []string{"", "admit", "enqueue"} {
		t.Run("lost-"+lost, func(t *testing.T) {
			f := newChatStartFixture(t)
			f.journal.fail = lost
			first, err := f.ingress.start(context.Background(), "start-once", chatStartInput())
			if lost == "" && (err != nil || first == nil) || lost != "" && (err == nil || first != nil) {
				t.Fatal("start outcome was misclassified", first, err)
			}
			writes, handles := len(f.journal.entries), len(f.ingress.handles)
			f.journal.fail = ""
			for _, changed := range []bool{false, true} {
				in := chatStartInput()
				if changed {
					in.Prompt = "Replacement must not replay lost admission"
				}
				out, err := f.ingress.start(context.Background(), "start-once", in)
				if err == nil || out != nil || len(f.journal.entries) != writes || len(f.ingress.handles) != handles || f.count("admit") != 1 || f.effects() != [4]int{} {
					t.Fatal("duplicate/unknown start minted another owner", out, err)
				}
			}
			if out, err := f.ingress.create(context.Background(), "start-once", chatComputerInput(false)); err == nil || out != nil || len(f.journal.entries) != writes || len(f.ingress.handles) != handles || f.effects() != [4]int{} {
				t.Fatal("legacy create bypassed consumed start operation", out, err)
			}
		})
	}
}

func TestChatStartNilCancelledAndCrossedCallsHaveNoEffects(t *testing.T) {
	var absent *ChatIngress
	if out, err := absent.start(context.Background(), "nil-owner", chatStartInput()); err == nil || out != nil {
		t.Fatal("nil ingress accepted start", out, err)
	}
	if err := absent.revokeAccount(context.Background(), "nil-owner", wire.ChatHandleRequest{HandleId: "unknown"}); err == nil {
		t.Fatal("nil ingress accepted revoke")
	}
	for _, fault := range []string{"nil-context", "cancelled", "empty-operation", "empty-session", "empty-prompt"} {
		t.Run(fault, func(t *testing.T) {
			f := newChatStartFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var selected context.Context = ctx
			in, operation := chatStartInput(), "invalid-call"
			switch fault {
			case "nil-context":
				selected = nil
			case "cancelled":
				cancel()
			case "empty-operation":
				operation = ""
			case "empty-session":
				in.SessionId = ""
			case "empty-prompt":
				in.Prompt = ""
			}
			out, err := f.ingress.start(selected, operation, in)
			if err == nil || out != nil || len(f.journal.entries) != 0 || len(f.ingress.handles) != 0 || f.effects() != [4]int{} {
				t.Fatal("invalid call admitted/dispatched", out, err)
			}
		})
	}
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "crossed-start")
	writes := len(f.journal.entries)
	for n, ctx := range []context.Context{nil, context.Background()} {
		if err := f.ingress.revokeAccount(ctx, fmt.Sprintf("unknown-revoke-%d", n), wire.ChatHandleRequest{HandleId: "unknown"}); err == nil {
			t.Fatal("nil/crossed revoke accepted")
		}
	}
	if _, err := f.ingress.create(context.Background(), "crossed-session-follow", func() wire.ChatCreate {
		in := chatStartFollowInput(started, started.Handle)
		in.SessionId = "another-session"
		return in
	}()); err == nil || len(f.journal.entries) != writes || f.effects() != [4]int{} {
		t.Fatal("crossed predecessor admitted", err)
	}
	h := f.prepare(t, started.Handle)
	if err := h.send(context.Background(), 10000); err != nil || f.physical.sends != 1 {
		t.Fatal("invalid revoke withdrew another owner", err)
	}
}

func chatStartWireCall(t *testing.T, s *ChatIngress, method, operation string, body any) (*desktop.Outcome, error) {
	t.Helper()
	return chatStartWireCallContext(context.Background(), t, s, method, operation, body)
}

func chatStartWireCallContext(ctx context.Context, t *testing.T, s *ChatIngress, method, operation string, body any) (*desktop.Outcome, error) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	route, exists := s.Methods()[method]
	if !exists || route.Handle == nil {
		t.Fatal("compound Chat wire route missing", method)
	}
	return route.Handle(ctx, desktop.Request{RequestID: "chat-start-test", OperationID: operation, Body: raw})
}

func TestChatStartWireRoutesReturnChatStartedAndEmpty(t *testing.T) {
	f := newChatStartFixture(t)
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.start", "wire-start", chatStartInput())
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
	h := f.prepare(t, started.Handle)
	before := f.effects()
	out, err = chatStartWireCall(t, f.ingress, "chat.conversation.account.revoke", "wire-revoke", wire.ChatHandleRequest{HandleId: started.Handle.HandleId})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("Empty", out.Data) != nil || f.effects() != before {
		t.Fatal("revoke wire response", out, err)
	}
	if err := h.send(context.Background(), 10000); err != nil {
		t.Fatal("wire revoke did not settle known not-sent result", err)
	}
	chatAccountAuthorizationRefused(t, f.chatComputerFixture, h.handle, h.binding, 0)
	if f.effects() != [4]int{before[0], before[1] + 1, before[2], before[3]} {
		t.Fatal("wire revoke permitted effective Send", f.effects())
	}
}

func TestChatStartWireRejectsMissingAndCrossedEnvelopesBeforeEffects(t *testing.T) {
	for _, method := range []string{"chat.conversation.start", "chat.conversation.account.revoke"} {
		for _, fault := range []string{"missing-operation", "null", "crossed-shape", "extra-authority"} {
			t.Run(method+"/"+fault, func(t *testing.T) {
				f := newChatStartFixture(t)
				operation := "wire-invalid"
				var body any = chatStartInput()
				if method == "chat.conversation.account.revoke" {
					body = wire.ChatHandleRequest{HandleId: "unknown"}
				}
				switch fault {
				case "missing-operation":
					operation = ""
				case "null":
					body = nil
				case "crossed-shape":
					if method == "chat.conversation.start" {
						body = wire.ChatHandleRequest{HandleId: "unknown"}
					} else {
						body = chatStartInput()
					}
				case "extra-authority":
					raw, _ := json.Marshal(body)
					var fields map[string]any
					if err := json.Unmarshal(raw, &fields); err != nil {
						t.Fatal(err)
					}
					fields["admission"] = wire.ChatComputerAdmissionResponse{}
					body = fields
				}
				out, err := chatStartWireCall(t, f.ingress, method, operation, body)
				if err == nil && (out == nil || out.Status == "ok") || len(f.journal.entries) != 0 || len(f.ingress.handles) != 0 || f.effects() != [4]int{} {
					t.Fatal("invalid/crossed wire envelope reached owner/browser", out, err)
				}
			})
		}
	}
}

// countdownContext stays live for a fixed number of Err observations and is
// cancelled afterwards, so a sweep visits every cancellation point in order.
type countdownContext struct {
	context.Context
	left int
}

func (c *countdownContext) Err() error {
	if c.left == 0 {
		return context.Canceled
	}
	c.left--
	return nil
}

func TestChatStartCancellationPointsKeepTheirOrderAndClassification(t *testing.T) {
	var seen []string
	for n := 0; ; n++ {
		if n > 100 {
			t.Fatal("start never completed")
		}
		f := newChatStartFixture(t)
		out, err := f.ingress.start(&countdownContext{Context: context.Background(), left: n}, "sweep", chatStartInput())
		if err == nil {
			break
		}
		if out != nil || f.effects() != [4]int{} {
			t.Fatal("cancelled start published a handle or dispatched", n, out)
		}
		var refusal readAccountRefusal
		kind := "unknown"
		if errors.As(err, &refusal) {
			kind = "refused"
		}
		if kind == "refused" && len(f.journal.entries) != 0 {
			t.Fatal("cancellation after publication was reported as refused", n, err)
		}
		seen = append(seen, fmt.Sprintf("%s %s journal=%d", kind, err, len(f.journal.entries)))
	}
	if got := strings.Join(seen, "\n"); got != chatStartCancellations {
		t.Fatalf("cancellation points changed:\n%s", got)
	}
}

const chatStartCancellations = `refused chat_start_invalid journal=0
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
	f.journal.after = func(kind string) {
		if kind == "enqueue" {
			cancel()
		}
	}
	out, err := chatStartWireCallContext(ctx, t, f.ingress, "chat.conversation.start", "cancelled-admission", chatStartInput())
	if out != nil || err == nil || len(f.ingress.handles) != 1 || f.effects() != [4]int{} {
		t.Fatal("cancellation after admission was not left unknown", out, err)
	}
}

func TestChatAccountRevokeFailureAfterItsMarkIsUnknownAndNeverReplayed(t *testing.T) {
	var seen []string
	for n := 0; ; n++ {
		if n > 20 {
			t.Fatal("revoke never completed")
		}
		f := newChatStartFixture(t)
		started := f.startOrdinary(t, "revoke-sweep")
		request := wire.ChatHandleRequest{HandleId: started.Handle.HandleId}
		err := f.ingress.revokeAccount(&countdownContext{Context: context.Background(), left: n}, "sweep", request)
		marked := len(f.ingress.revoked)
		again := f.ingress.revokeAccount(context.Background(), "sweep-again", request)
		var refusal readAccountRefusal
		kind := "unknown"
		if errors.As(err, &refusal) {
			kind = "refused"
		}
		if marked == 1 && (again == nil || again.Error() != "chat_account_revoke_refused") {
			t.Fatal("a spent revoke attempt was replayed", n, err, again)
		}
		if err == nil {
			break
		}
		seen = append(seen, fmt.Sprintf("%s %s marked=%d", kind, err, marked))
	}
	if got := strings.Join(seen, "\n"); got != chatRevokeCancellations {
		t.Fatalf("cancellation points changed:\n%s", got)
	}
}

const chatRevokeCancellations = `refused chat_account_revoke_refused marked=0
unknown CHAT_ACCOUNT_APPROVAL_CANCELLED marked=1
unknown chat_account_revoke_unconfirmed marked=1
unknown chat_account_revoke_unconfirmed marked=1`

func TestChatRefusedCreateKeepsItsOperationClaimed(t *testing.T) {
	ctx := context.Background()
	f := newChatStartFixture(t)
	missing := "missing-previous"
	in := chatComputerInput(false)
	in.PreviousHandle = &missing
	if _, err := f.ingress.create(ctx, "refused-once", in); err == nil || err.Error() != "chat_previous_handle_refused" {
		t.Fatal(err)
	}
	if out, err := f.ingress.create(ctx, "refused-once", chatComputerInput(false)); out != nil || err == nil || err.Error() != "chat_ingress_refused" {
		t.Fatal("refused operation ID was released", out, err)
	}
	if len(f.journal.entries) != 0 {
		t.Fatal("refused create published")
	}
}

func TestChatFollowRefusesATurnGenerationThatCannotAdvance(t *testing.T) {
	f := newChatStartFixture(t)
	started := f.startOrdinary(t, "overflow-start")
	id := started.Handle.HandleId
	h := f.ingress.handles[id]
	h.binding.TurnGeneration = math.MaxUint64
	f.ingress.handles[id] = h
	writes := len(f.journal.entries)
	out, err := f.ingress.create(context.Background(), "overflow-follow", chatStartFollowInput(started, started.Handle))
	if out != nil || err == nil || err.Error() != "chat_previous_handle_refused" || len(f.journal.entries) != writes {
		t.Fatal("generation overflow was admitted", out, err)
	}
}

func TestChatPrepareWithoutARetainedHandleStaysUnknown(t *testing.T) {
	f := newChatStartFixture(t)
	if _, err := f.ingress.facade.Create(context.Background(), chatAccountAuthorizationInput()); err != nil {
		t.Fatal(err)
	}
	out, err := chatStartWireCall(t, f.ingress, "chat.conversation.prepare", "unowned-prepare", wire.ChatDeadline{DeadlineMillis: desktop.Decimal(uint64(time.Now().Add(10 * time.Second).UnixMilli()))})
	if out != nil || err == nil || err.Error() != "chat_prepared_owner_unknown" {
		t.Fatal("a prepared turn without a handle was not left unknown", out, err)
	}
}

func TestChatIngressMethodSetAndConcurrency(t *testing.T) {
	f := newChatComputerFixture(t)
	var got []string
	for name, method := range f.ingress.Methods() {
		if method.Handle == nil || method.AfterReply != nil {
			t.Fatal("method shape changed", name)
		}
		got = append(got, fmt.Sprintf("%s %t", name, method.Concurrent))
	}
	slices.Sort(got)
	want := []string{
		"chat.caller.begin false", "chat.caller.check false", "chat.caller.claim false", "chat.caller.issue false", "chat.caller.output false", "chat.caller.return false",
		"chat.conversation.account.revoke false", "chat.conversation.cancel true", "chat.conversation.create false", "chat.conversation.events false",
		"chat.conversation.frame.ack false", "chat.conversation.observe true", "chat.conversation.prepare true", "chat.conversation.result false",
		"chat.conversation.result.ack false", "chat.conversation.resume true", "chat.conversation.send true", "chat.conversation.start false",
		"chat.conversation.state false", "chat.conversation.submission false",
	}
	if !slices.Equal(got, want) {
		t.Fatal(got)
	}
}

func TestChatModelPolicyBoundsItsWireArrays(t *testing.T) {
	base := chatStartInput()
	harnesses := func(n int) []wire.ChatHarnessPolicy {
		out := make([]wire.ChatHarnessPolicy, n)
		for i := range out {
			out[i] = base.Policy.Harnesses[0]
			out[i].Name = fmt.Sprintf("harness-%d", i)
		}
		return out
	}
	models := func(n int) []wire.ChatConfiguredModel {
		out := make([]wire.ChatConfiguredModel, n)
		for i := range out {
			out[i] = base.Policy.Harnesses[0].Models[0]
			out[i].Alias = fmt.Sprintf("model-%d", i)
		}
		return out
	}
	profiles := func(n int) []wire.ChatBrowserModelProfile {
		out := make([]wire.ChatBrowserModelProfile, n)
		for i := range out {
			out[i] = base.Profiles[0]
		}
		return out
	}
	efforts := func(n int) []wire.ChatBrowserModelProfile {
		out := profiles(1)
		out[0].Efforts = make([]wire.ChatModelEffort, n)
		return out
	}
	for _, test := range []struct {
		name            string
		harnesses, size int
		profiles        []wire.ChatBrowserModelProfile
		valid           bool
	}{
		{"one", 1, 1, profiles(1), true},
		{"maximum", 16, 64, profiles(128), true},
		{"maximum-efforts", 1, 1, efforts(32), true},
		{"no-harness", 0, 1, profiles(1), false},
		{"harnesses", 17, 1, profiles(1), false},
		{"no-model", 1, 0, profiles(1), false},
		{"models", 1, 65, profiles(1), false},
		{"no-profile", 1, 1, nil, false},
		{"profiles", 1, 1, profiles(129), false},
		{"no-effort", 1, 1, efforts(0), false},
		{"efforts", 1, 1, efforts(33), false},
	} {
		policy := wire.ChatModelPolicy{DefaultHarness: "harness-0", Harnesses: harnesses(test.harnesses)}
		for i := range policy.Harnesses {
			policy.Harnesses[i].Models = models(test.size)
		}
		mapped, out, err := chatModelPolicy(policy, test.profiles)
		if test.valid {
			if err != nil || len(mapped.Harnesses) != test.harnesses || len(out) != len(test.profiles) || mapped.DefaultHarness != "harness-0" {
				t.Fatal(test.name, err)
			}
		} else if err == nil || err.Error() != "chat_model_selection_invalid" || out != nil {
			t.Fatal(test.name, "admitted", err)
		}
	}
}
