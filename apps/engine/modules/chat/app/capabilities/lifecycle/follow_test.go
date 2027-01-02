package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestConversationCanonicalFollowupAndIncrementalResult(t *testing.T) {
	bytes, err := os.ReadFile("../../../inbound/peers/conversation/testdata/followup.json")
	if err != nil {
		t.Fatal(err)
	}
	var vector struct {
		Selection    selection.Selection `json:"selection"`
		Conversation string              `json:"provider_conversation"`
		Turns        []struct {
			Operation string
			Turn      string
			Prompt    string
			User      string `json:"user_turn"`
			Reply     string
			Segments  []struct {
				ID   string
				Text string
			}
		}
	}
	if err := json.Unmarshal(bytes, &vector); err != nil {
		t.Fatal(err)
	}
	s, b, j, retained := conversationOwner(t)
	ctx := context.Background()
	first := input("1")
	first.Selection = vector.Selection
	first.Prompt = vector.Turns[0].Prompt
	c, err := createOn(s, ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	binding, err := prepareOn(s, ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	b.events = observations(vector.Turns[0].User, vector.Turns[0].Reply, vector.Turns[0].Segments[0].Text)
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	if _, err := c.Result(ctx); err != domain.ErrLifecycleUnsettled {
		t.Fatalf("early result=%v", err)
	}
	early, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(early) != 4 || !strings.Contains(string(early[3].Data), "response.output_text.delta") || strings.Contains(string(early[3].Data), "response.completed") {
		t.Fatalf("incremental frames=%+v", early)
	}
	if _, err := followOn(s, ctx, c, followInput()); err != domain.ErrLifecycleUnsettled {
		t.Fatalf("unsettled follow=%v", err)
	}
	observeOK(t, c)
	result, err := c.Result(ctx)
	if err != nil || !result.Complete || result.Text != "pear" || result.Acknowledged || result.Observed != fixtureFacts(vector.Selection).Projection() {
		t.Fatalf("result=%+v %v", result, err)
	}
	for n := 0; n < 2; n++ {
		if _, err := c.Result(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Events(ctx, 0); err != nil {
			t.Fatal(err)
		}
	}
	replay, err := createOn(s, ctx, first)
	if err != nil || replay != c {
		t.Fatalf("replay=%p %v", replay, err)
	}
	if len(b.sent) != 1 {
		t.Fatal("reads redispatched")
	}
	if _, err := followOn(s, ctx, c, followInput()); err != domain.ErrLifecycleUnsettled {
		t.Fatal("result read released slot")
	}
	if err := c.acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	if _, err := followOn(s, ctx, c, followInput()); err != domain.ErrLifecycleUnsettled {
		t.Fatal("ACK without quiescence released")
	}
	observeOK(t, c)
	second := followInput()
	second.Prompt = vector.Turns[1].Prompt
	next, err := followOn(s, ctx, c, second)
	if err != nil {
		t.Fatal(err)
	}
	nextBinding, err := prepareOn(s, ctx, 100)
	if err != nil {
		t.Fatal(err)
	}
	if nextBinding.Document.ConversationID != vector.Conversation || binding.Document.ConversationID != "" || binding.Document.ProviderState != turn.ProviderHome || nextBinding.Document.ProviderState != turn.ProviderBound || nextBinding.Reservation.Ordinal != binding.Reservation.Ordinal || nextBinding.Reservation.Generation != binding.Reservation.Generation+1 {
		t.Fatalf("follow binding=%+v", nextBinding)
	}
	b.events = observations(vector.Turns[1].User, vector.Turns[1].Reply, vector.Turns[1].Segments[0].Text)
	if err := next.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, next)
	observeOK(t, next)
	observeOK(t, next)
	nextResult, err := next.Result(ctx)
	if err != nil || !nextResult.Complete || nextResult.Text != "pear" {
		t.Fatalf("next=%+v %v", nextResult, err)
	}
	if len(b.sent) != 2 || len(b.verifies) != 2 || b.sent[0].Verification.EvidenceID == b.sent[1].Verification.EvidenceID || b.verifies[1].PreviousUserTurnID != vector.Turns[0].User || b.verifies[1].PreviousReplyID != vector.Turns[0].Reply || b.verifies[1].Binding != *nextBinding {
		t.Fatal("fresh exact followup verification missing")
	}
	encoded, _ := json.Marshal(j.writes)
	if strings.Contains(string(encoded), "pear") || strings.Contains(string(encoded), "fixture prompt") {
		t.Fatal("journal disclosed private content")
	}
	if retained.calls != 2 || string(retained.payload) != "pear" {
		t.Fatal("actual known retention missing")
	}
}

func TestFollowBindingChangesRefuseBeforeSecondSend(t *testing.T) {
	for _, fault := range []string{"conversation", "reuse", "model", "user"} {
		t.Run(fault, func(t *testing.T) {
			s, b, _, _ := conversationOwner(t)
			c, in := completedFirst(t, s, b)
			next, err := followOn(s, context.Background(), c, in)
			if err != nil {
				t.Fatal(err)
			}
			if fault == "conversation" {
				b.prepareOther = true
			}
			_, err = prepareOn(s, context.Background(), 100)
			if fault == "conversation" {
				if err != domain.ErrLifecycleUnsettled {
					t.Fatal("wrong conversation prepared")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			b.verifyFault = fault
			if err := next.Send(context.Background(), 100); err != domain.ErrLifecycleUnsettled {
				t.Fatal("invalid follow witness accepted")
			}
			if len(b.sent) != 1 {
				t.Fatal("follow failure sent")
			}
		})
	}
}

func TestConversationCannotForkOldSettledTurn(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	first, in := completedFirst(t, s, b)
	if _, err := followOn(s, context.Background(), first, in); err != nil {
		t.Fatal(err)
	}
	fork := in
	fork.Binding.OperationID = "fork-operation"
	fork.Binding.TurnID = "fork-turn"
	fork.Binding.TurnGeneration++
	if _, err := followOn(s, context.Background(), first, fork); err != domain.ErrTurnConflict {
		t.Fatalf("old turn forked: %v", err)
	}
}

// These CPU fixtures use the real owner/gate/queue and existing injected doubles.
// They do not prove native, filesystem, browser, provider or package behavior.
func assertFollowState(t *testing.T, c *liveConversation, want [5]bool) conversation.State {
	t.Helper()
	b := c.owner.deps.Browser.(*conversationBrowser)
	j := c.owner.deps.Journal.(*journalFixture)
	r := c.owner.deps.Results.(*resultFixture)
	before := ownerReadProbe(t, c)
	writes, prepares, verifies, sends, retains := j.count(), len(b.prepares), len(b.verifies), len(b.sent), r.calls
	var state conversation.State
	if err := c.WithConversation(context.Background(), func(s conversation.State) error {
		state = s
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got := [5]bool{state.HasResult, state.DeliveryAcknowledged, state.LifecycleSettled, state.Released, state.FollowReady}
	if got != want || state.Unsent || state.Binding != c.handle.fixed || state.Requested != c.handle.target.Selection {
		t.Fatalf("state=%+v flags=%v want=%v", state, got, want)
	}
	assertOwnerReadUnchanged(t, c, before)
	if j.count() != writes || len(b.prepares) != prepares || len(b.verifies) != verifies || len(b.sent) != sends || r.calls != retains {
		t.Fatal("state read invoked an effect port")
	}
	return state
}

func followCompleted(t *testing.T) (*Capability, *liveConversation, *conversationBrowser, *journalFixture, *resultFixture) {
	t.Helper()
	s, b, j, r := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 3; n++ {
		observeOK(t, c)
	}
	return s, c, b, j, r
}

func TestFollowStateRequiresAcknowledgementSettlementAndCommittedRelease(t *testing.T) {
	for _, ackFirst := range []bool{true, false} {
		name := "settlement-first"
		if ackFirst {
			name = "ack-first"
		}
		t.Run(name, func(t *testing.T) {
			s, c, _, j, retained := followCompleted(t)
			ctx := context.Background()
			result, err := c.Result(ctx)
			if err != nil || !result.Complete || result.Text != "pear" {
				t.Fatal("actual completed result missing", result, err)
			}
			assertFollowState(t, c, [5]bool{true, false, false, false, false})
			view := queueView(t, s, c)
			ack := acknowledge(result.ResultID)
			quiet := settle(turn.QuiescenceEvidence{
				Binding:   view.Binding,
				ResultID:  result.ResultID,
				Sequence:  view.LastSequence + 1,
				Confirmed: true,
			})
			first, second := ack, quiet
			want := [5]bool{true, true, false, false, false}
			if !ackFirst {
				first, second = quiet, ack
				want = [5]bool{true, false, true, false, false}
			}
			if _, err := applyOn(s, ctx, c.handle, first); err != nil {
				t.Fatal(err)
			}
			assertFollowState(t, c, want)
			if _, err := followOn(s, ctx, c, followInput()); err != domain.ErrLifecycleUnsettled {
				t.Fatal("one prerequisite permitted Follow", err)
			}
			if _, err := applyOn(s, ctx, c.handle, second); err != nil {
				t.Fatal(err)
			}
			// Each transition commits separately, so both witnesses
			// can be observed before the original release is committed.
			assertFollowState(t, c, [5]bool{true, true, true, false, false})
			if _, err := followOn(s, ctx, c, followInput()); err != domain.ErrLifecycleUnsettled {
				t.Fatal("unreleased turn permitted Follow", err)
			}
			before, err := c.Result(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := applyOn(s, ctx, c.handle, release(view.Reservation)); err != nil {
				t.Fatal(err)
			}
			state := assertFollowState(t, c, [5]bool{true, true, true, true, true})
			if state.Prepared || j.writes[len(j.writes)-1].Entry.Kind != "release" || c.handle.releasedRevision != j.writes[len(j.writes)-1].Revision {
				t.Fatal("release was inferred from retained queue binding")
			}
			after, err := c.Result(ctx)
			if err != nil || *after != *before || retained.calls != 1 || string(retained.payload) != "pear" {
				t.Fatal("projection changed retained result", after, err)
			}
		})
	}
}

func TestFollowStateRunningReadsAreObservationOnly(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	c, err := createOn(s, ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	state := assertFollowState(t, c, [5]bool{})
	if state.Prepared {
		t.Fatal("queued turn advertised preparation")
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if !assertFollowState(t, c, [5]bool{}).Prepared {
		t.Fatal("existing prepared state lost")
	}
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal("observation changed explicit Send behavior", err)
	}
	assertFollowState(t, c, [5]bool{})
	observeOK(t, c)
	assertFollowState(t, c, [5]bool{})
	observeOK(t, c)
	assertFollowState(t, c, [5]bool{})
	observeOK(t, c)
	assertFollowState(t, c, [5]bool{true, false, false, false, false})
	if len(b.sent) != 1 {
		t.Fatal("state reads sent again")
	}
}

func TestFollowStateAutomaticReleaseInBothOrders(t *testing.T) {
	for _, ackFirst := range []bool{true, false} {
		t.Run(map[bool]string{
			true:  "ack-first",
			false: "settlement-first",
		}[ackFirst], func(t *testing.T) {
			_, c, _, _, _ := followCompleted(t)
			ack := func() {
				if err := c.acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
					t.Fatal(err)
				}
			}
			if ackFirst {
				ack()
				assertFollowState(t, c, [5]bool{true, true, false, false, false})
				observeOK(t, c)
			} else {
				observeOK(t, c)
				assertFollowState(t, c, [5]bool{true, false, true, false, false})
				ack()
			}
			assertFollowState(t, c, [5]bool{true, true, true, true, true})
		})
	}
}

func TestFollowStateOldHandleRetainsResultAndExactSuccessorReplay(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx := context.Background()
	first, in := completedFirst(t, s, b)
	assertFollowState(t, first, [5]bool{true, true, true, true, true})
	released := first.handle.releasedRevision
	before, err := first.Result(ctx)
	if err != nil {
		t.Fatal(err)
	}
	next, err := followOn(s, ctx, first, in)
	if err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, first, [5]bool{true, true, true, true, false})
	assertFollowState(t, next, [5]bool{})
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	b.events = observations("user-2", "reply-2", "next answer")
	if err := next.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 4; n++ {
		observeOK(t, next)
	}
	if err := next.acknowledge(ctx, in.Binding.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, next, [5]bool{true, true, true, true, true})
	thirdInput := in
	thirdInput.Binding.OperationID, thirdInput.Binding.TurnID = "operation-3", "turn-3"
	thirdInput.Binding.TurnGeneration++
	if _, err := followOn(s, ctx, next, thirdInput); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, next, [5]bool{true, true, true, true, false})
	assertFollowState(t, first, [5]bool{true, true, true, true, false})
	writes, sends := j.count(), len(b.sent)
	replay, err := followOn(s, ctx, first, in)
	if err != nil || replay != next {
		t.Fatal("exact known successor replay changed", replay, err)
	}
	changed := in
	changed.Prompt += " changed"
	if _, err := followOn(s, ctx, first, changed); err != domain.ErrTurnConflict {
		t.Fatal("changed intent replay accepted", err)
	}
	if _, err := followOn(s, ctx, first, thirdInput); err != domain.ErrTurnConflict {
		t.Fatal("old handle permitted a fork", err)
	}
	after, err := first.Result(ctx)
	if err != nil || *after != *before || first.handle.releasedRevision != released || j.count() != writes || len(b.sent) != sends {
		t.Fatal("old handle observation/replay changed result or released again", after, err)
	}
}

func TestFollowStateUnknownReleaseIsUnavailable(t *testing.T) {
	for _, fault := range []string{"nil", "error", "revision"} {
		t.Run(fault, func(t *testing.T) {
			_, c, b, j, _ := followCompleted(t)
			observeOK(t, c)
			assertFollowState(t, c, [5]bool{true, false, true, false, false})
			j.hook = func(w repoport.JournalWrite) {
				if w.Entry.Kind == "release" {
					called := false
					if err := c.WithConversation(context.Background(), func(conversation.State) error { called = true; return nil }); !errors.Is(err, domain.ErrLifecycleBusy) || called {
						t.Fatal("pending release published state", err)
					}
					j.fault = fault
				}
			}
			if err := c.acknowledge(context.Background(), c.handle.fixed.OperationID); err != domain.ErrLifecycleUnsettled {
				t.Fatal("unknown release became known", err)
			}
			if c.handle.releasedRevision != 0 {
				t.Fatal("unknown release published original revision")
			}
			before, writes, sends := ownerReadProbe(t, c), j.count(), len(b.sent)
			called := false
			if err := c.WithConversation(context.Background(), func(conversation.State) error { called = true; return nil }); err != domain.ErrLifecycleUnsettled || called {
				t.Fatal("unknown owner published state", err)
			}
			assertOwnerReadUnchanged(t, c, before)
			if j.count() != writes || len(b.sent) != sends {
				t.Fatal("unknown release read retried")
			}
		})
	}
}

// unfinished holds the turn, reply and text of done, with no completion.
func unfinished(t *testing.T, done output.State) output.State {
	t.Helper()
	accepted, _, err := output.New(len(done.Text()), "", "").Accept(done.UserID())
	if err != nil {
		t.Fatal(err)
	}
	held, _, err := accepted.Block(done.UserID(), done.ReplyID(), "segment", done.Text())
	if err != nil {
		t.Fatal(err)
	}
	return held
}

func TestFollowStateRequiresActualOutputCompletion(t *testing.T) {
	s, c, _, _, _ := followCompleted(t)
	// A domain result and all lifecycle receipts cannot substitute for the
	// actual semantic output completion owned by this same handle.
	s.deps.Gate.Lock()
	c.handle.output = unfinished(t, c.handle.output)
	s.deps.Gate.Unlock()
	observeOK(t, c)
	if err := c.acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, false})
	if _, err := followOn(s, context.Background(), c, followInput()); err != domain.ErrLifecycleUnsettled {
		t.Fatal("domain completion substituted for actual output", err)
	}
}

func TestFollowStateToolCallAndUnknownOutcomeNeverReady(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("fixture-user", "fixture-reply", "useful before tool; ")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	if err := c.acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, true})
	unknownOwner, b, _, _ := conversationOwner(t)
	unknown, _ := createPrepared(t, unknownOwner)
	b.sendReplyFault = "nil"
	if err := unknown.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, unknown, [5]bool{true, false, false, false, false})
	if err := unknown.acknowledge(context.Background(), unknown.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, unknown, [5]bool{true, true, false, false, false})
	if _, err := followOn(unknownOwner, context.Background(), unknown, followInput()); err != domain.ErrLifecycleUnsettled {
		t.Fatal("unknown outcome permitted Follow", err)
	}
}

func TestFollowStateReleasedRefusalIsNotCompleted(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	b.events[2].Kind = browser.Refused
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 4; n++ {
		observeOK(t, c)
	}
	if err := c.acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, false})
	if _, err := followOn(s, context.Background(), c, followInput()); err != domain.ErrLifecycleUnsettled {
		t.Fatal("released refusal permitted Follow", err)
	}
}

func TestFollowStateObservingAndFrozenOwner(t *testing.T) {
	s, c, b, _, _ := followCompleted(t)
	b.observeHook = func(browser.ObserveCommand) {
		called := false
		if err := c.WithConversation(context.Background(), func(conversation.State) error { called = true; return nil }); !errors.Is(err, domain.ErrLifecycleBusy) || called {
			t.Fatal("observing handle published state", err)
		}
	}
	observeOK(t, c)
	if err := c.acknowledge(context.Background(), c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, true})
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	assertFollowState(t, c, [5]bool{true, true, true, true, false})
	if _, err := followOn(s, context.Background(), c, followInput()); err != domain.ErrLifecycleFrozen {
		t.Fatal("frozen owner permitted Follow", err)
	}
	sentinel := errors.New("inspect failure")
	if err := c.WithConversation(context.Background(), func(conversation.State) error { return sentinel }); err != sentinel {
		t.Fatal("inspection failure changed", err)
	}
}

// unqueuedFollow admits a Follow whose queueing finds the journal held by
// another turn: it is admitted and nothing will ever start it.
func unqueuedFollow(t *testing.T, s *Capability, j *journalFixture, previous *liveConversation, in conversation.Input) *liveConversation {
	t.Helper()
	w := newOtherWriter(t, s, j)
	gate := s.deps.Gate
	s.deps.Gate = &unlockGate{
		Gate: gate,
		released: func() {
			if !w.started && s.pending == nil && s.handles[in.Binding.OperationID] != nil {
				w.start()
			}
		},
	}
	c, err := followOn(s, context.Background(), previous, in)
	if c == nil || err != domain.ErrLifecycleUnavailable {
		t.Fatal("the Follow was not left unqueued", c, err)
	}
	w.finish()
	s.deps.Gate = gate
	return c
}

func secondFollowInput() conversation.Input {
	i := followInput()
	i.Binding.TurnID, i.Binding.OperationID = "turn-3", "operation-3"
	i.Prompt = "Return the other fixture nonce."
	return i
}

func TestFollowTakesThePlaceOfASuccessorThatWasNeverQueued(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled=%t", cancelled), func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx := context.Background()
			previous, in := completedFirst(t, s, b)
			lost := unqueuedFollow(t, s, j, previous, in)
			if cancelled {
				if _, err := cancelOn(s, ctx, lost.handle, lost.handle.fixed.OperationID); err != nil {
					t.Fatal(err)
				}
			}
			retried := func() {
				t.Helper()
				writes := j.count()
				again, err := followOn(s, ctx, previous, in)
				if again != lost || err != domain.ErrLifecycleUnavailable || j.count() != writes {
					t.Fatal("exact retry of the unqueued Follow changed its answer", again == lost, err)
				}
			}
			retried()
			assertFollowState(t, previous, [5]bool{true, true, true, true, true})
			sends := len(b.sent)
			next, err := followOn(s, ctx, previous, secondFollowInput())
			if err != nil || next == nil {
				t.Fatal("the unqueued Follow kept the conversation", err)
			}
			assertFollowState(t, previous, [5]bool{true, true, true, true, false})
			retried()
			// The replaced turn can no longer be queued or sent by anyone.
			writes := j.count()
			if _, err := applyOn(s, ctx, lost.handle, enqueue()); err != domain.ErrTurnTransition || j.count() != writes {
				t.Fatal("the replaced turn was queued", err)
			}
			if err := lost.Send(ctx, 100); err == nil || j.count() != writes || len(b.sent) != sends {
				t.Fatal("the replaced turn was sent", err)
			}
			binding, err := prepareOn(s, ctx, 100)
			if err != nil || binding.Reservation.Identity.OperationID != secondFollowInput().Binding.OperationID {
				t.Fatal("another turn took the view", binding, err)
			}
			if err := next.Send(ctx, 100); err != nil || len(b.sent) != sends+1 {
				t.Fatal(err, len(b.sent))
			}
		})
	}
}

// A successor keeps its place while its creator is still queueing it, and once
// anyone has queued it.
func TestFollowOverASuccessorThatMayStartStillConflicts(t *testing.T) {
	t.Run("queueing", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		ctx := context.Background()
		previous, in := completedFirst(t, s, b)
		gate := s.deps.Gate
		asked := false
		s.deps.Gate = &unlockGate{
			Gate: gate,
			released: func() {
				if !asked && s.pending == nil && s.handles[in.Binding.OperationID] != nil {
					asked = true
					writes := j.count()
					if c, err := followOn(s, ctx, previous, secondFollowInput()); c != nil || err != domain.ErrTurnConflict || j.count() != writes {
						t.Fatal("a Follow overtook a queueing", c != nil, err)
					}
				}
			},
		}
		if _, err := followOn(s, ctx, previous, in); err != nil || !asked {
			t.Fatal(asked, err)
		}
	})
	t.Run("queued by another writer", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		ctx := context.Background()
		previous, in := completedFirst(t, s, b)
		lost := unqueuedFollow(t, s, j, previous, in)
		applyOK(t, s, lost.handle, enqueue())
		writes := j.count()
		if c, err := followOn(s, ctx, previous, secondFollowInput()); c != nil || err != domain.ErrTurnConflict || j.count() != writes {
			t.Fatal("a Follow replaced a queued turn", c != nil, err)
		}
	})
}

func TestFollowRefusesAnotherOwnersConversation(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	previous, next := completedFirst(t, s, b)
	other, _, journal, _ := conversationOwner(t)
	if c, err := followOn(other, context.Background(), previous, next); c != nil || err != domain.ErrLifecycleInvalid || journal.count() != 0 {
		t.Fatal("another owner's conversation was followed", c, err)
	}
}

type foreignLive struct {
	capabilityport.LiveConversation
}

func TestFollowRefusesAConversationOfAnotherOwner(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	other, _, _, _ := conversationOwner(t)
	ctx := context.Background()
	theirs, err := other.Create(ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	for name, previous := range map[string]capabilityport.LiveConversation{
		"none":            nil,
		"foreign":         foreignLive{},
		"absent":          (*liveConversation)(nil),
		"another owner's": theirs,
	} {
		if live, err := s.Follow(ctx, capabilityport.FollowParams{
			Previous: previous,
			Input:    followInput(),
		}); live != nil || !errors.Is(err, domain.ErrLifecycleInvalid) && !errors.Is(err, domain.ErrLifecycleMismatch) || len(j.writes) != 0 {
			t.Fatal(name, live, err)
		}
	}
}
