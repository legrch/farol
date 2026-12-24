package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	conversation "github.com/legrch/farol/apps/engine/modules/chat/contracts/conversation"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestChatStartRevokeAnyHandleHasNoBrowserIOAndPreventsSend(t *testing.T) {
	for _, revokeVia := range []string{"first-before-send", "first-after-follow", "successor"} {
		t.Run(revokeVia, func(t *testing.T) {
			ctx := context.Background()
			f := newChatStartFixture(t)
			started := f.startOrdinary(t, "revoke-start")
			first := f.prepare(t, started.Handle)
			target, selected, sends := first, started.Handle, 0
			if revokeVia != "first-before-send" {
				if err := first.Send(ctx, 10000); err != nil {
					t.Fatal(err)
				}
				finishTurn(t, first.Conversation)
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
			if err := target.Send(ctx, 10000); err != nil {
				t.Fatal("revoked approval did not settle known not-sent result", err)
			}
			assertRefusedSend(t, f.chatFixture, target.Conversation, target.Binding, sends)
			if f.physical.prepares != before[0] || f.verifications != before[1]+1 || f.physical.sends != before[2] || f.physical.observes != before[3] {
				t.Fatal("revoked disclosure performed effects beyond final verification", f.effects())
			}
			writes, effects := len(f.journal.entries), f.effects()
			if target.ID != first.ID {
				if err := first.Send(ctx, 10000); err == nil || f.effects() != effects || len(f.journal.entries) != writes {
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
	if err := firstOwned.Send(context.Background(), 10000); err != nil || f.effects() != [4]int{1, 1, 0, 0} {
		t.Fatal("revoked original disclosed prompt", err, f.effects())
	}
	assertRefusedSend(t, f.chatFixture, firstOwned.Conversation, firstOwned.Binding, 0)
	secondOwned := f.prepare(t, second.Handle)
	if err := secondOwned.Send(context.Background(), 10000); err != nil || f.physical.sends != 1 {
		t.Fatal("another conversation inherited foreign revocation", err)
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
		_, _ = f.ingress.create(ctx, fmt.Sprintf("fill-%d", n), chatInput(false))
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
		var refused refusal
		kind := "unknown"
		if errors.As(err, &refused) {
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

// A caller that leaves once its one attempt is spent must not leave the approval
// active: no second attempt exists, so a later Send would disclose the prompt.
func TestChatAccountRevokeWithdrawsAfterItsCallerLeaves(t *testing.T) {
	for _, via := range []string{"before-first-send", "original", "successor"} {
		t.Run(via, func(t *testing.T) {
			for left := 1; ; left++ { // zero observations cancels before the mark
				if left > 20 {
					t.Fatal("revoke never completed")
				}
				ctx := context.Background()
				f := newChatStartFixture(t)
				started := f.startOrdinary(t, "leaving-start")
				first := f.prepare(t, started.Handle)
				target, selected, sends := first, started.Handle, 0
				if via != "before-first-send" {
					if err := first.Send(ctx, 10000); err != nil {
						t.Fatal(err)
					}
					finishTurn(t, first.Conversation)
					next := f.follow(t, started, "leaving-follow")
					target, sends = f.prepare(t, next), 1
					if via == "successor" {
						selected = next
					}
				}
				err := f.ingress.revokeAccount(&countdownContext{Context: ctx, left: left}, "leaving-revoke", wire.ChatHandleRequest{HandleId: selected.HandleId})
				if sent := target.Send(ctx, 10000); sent != nil || f.physical.sends != sends {
					t.Fatal("a departed caller left the approval active", left, err, sent, f.physical.sends)
				}
				assertRefusedSend(t, f.chatFixture, target.Conversation, target.Binding, sends)
				if target.ID != first.ID {
					if again := first.Send(ctx, 10000); again == nil || f.physical.sends != sends {
						t.Fatal("the original handle disclosed after withdrawal", left, again)
					}
				}
				if err == nil {
					if left == 1 {
						t.Fatal("no cancellation point followed the mark")
					}
					return
				}
				if err.Error() != "chat_account_revoke_unconfirmed" {
					t.Fatal("a departed caller got another answer", left, err)
				}
			}
		})
	}
}

const chatRevokeCancellations = `refused chat_account_revoke_refused marked=0
unknown chat_account_revoke_unconfirmed marked=1`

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
			if err := first.Send(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			finishTurn(t, first.Conversation)
			next := f.follow(t, started, "capacity-follow")
			target := f.prepare(t, next)
			selected := started.Handle
			if via == "successor" {
				selected = next
			}
			invalid := chatStartInput()
			invalid.Profiles[0].Executor = "unsupported"
			_, baseline := f.ingress.start(ctx, "capacity-invalid-first", invalid)
			if baseline == nil || baseline.Error() == "chat_ingress_refused" {
				t.Fatal("invalid model was not admitted far enough to be refused for its model", baseline)
			}
			const claims = 10000
			for n := range claims {
				if out, err := f.ingress.start(ctx, fmt.Sprintf("capacity-invalid-%d", n), invalid); err == nil || out != nil || err.Error() != baseline.Error() {
					t.Fatal("claim past the former budget was not admitted like the first", n, out, err)
				}
			}
			if f.ingress.used.Len() < claims {
				t.Fatal("settled claims were evicted", f.ingress.used.Len())
			}
			// A legacy follow with an unknown predecessor is admitted and then
			// refused for its predecessor, not for the ledger.
			badPrevious := "missing-previous"
			legacy := chatInput(false)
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
			if err := f.ingress.revokeAccount(ctx, "capacity-withdraw-again", request); err == nil || err.Error() != refusal("chat_account_revoke_refused").Error() {
				t.Fatal("second revoke attempt for one account owner was admitted", err)
			}
			if err := target.Send(ctx, 10000); err != nil {
				t.Fatal(err)
			}
			assertRefusedSend(t, f.chatFixture, target.Conversation, target.Binding, 1)
			if f.physical.sends != before[2] {
				t.Fatal("withdrawal disclosed", f.effects())
			}
		})
	}
}
