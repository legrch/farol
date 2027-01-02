package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	hexdigest "github.com/legrch/farol/apps/engine/kernel/domain/digest"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	lifecyclerepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
)

func TestConversationSixthWaitsWithoutCreatingSixthView(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	var first *liveConversation
	for n := 1; n <= 6; n++ {
		c, err := createOn(s, ctx, input(fmt.Sprint(n)))
		if err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			first = c
		}
	}
	for n := 1; n <= 5; n++ {
		binding, err := prepareOn(s, ctx, 100)
		if err != nil || binding.Reservation.Ordinal != uint8(n) {
			t.Fatalf("slot %d: %+v %v", n, binding, err)
		}
	}
	if _, err := prepareOn(s, ctx, 100); err != domain.ErrTurnCapacity || len(b.prepares) != 5 {
		t.Fatalf("sixth prepared: %v", err)
	}
	b.events = observations("user-1", "reply-1", "pear")
	if err := first.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, first)
	observeOK(t, first)
	observeOK(t, first)
	observeOK(t, first)
	if _, err := prepareOn(s, ctx, 100); err != domain.ErrTurnCapacity {
		t.Fatal("quiescence without ACK reused")
	}
	if err := first.acknowledge(ctx, first.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	binding, err := prepareOn(s, ctx, 100)
	if err != nil || len(b.prepares) != 6 || binding.Reservation.Identity.TaskID != "task-6" || binding.Reservation.Ordinal != 1 || binding.Reservation.Generation != 2 {
		t.Fatalf("sixth=%+v %v", binding, err)
	}
}

func TestConversationPromptByteBoundaries(t *testing.T) {
	for _, corpus := range conversationByteCorpora() {
		for _, size := range []int{8191, 8192, 8193} {
			t.Run(fmt.Sprintf("%s/%d", corpus.name, size), func(t *testing.T) {
				s, browser, journal, retained := conversationOwner(t)
				ctx := context.Background()
				in := input("1")
				in.Prompt = conversationByteText(t, corpus, size)
				writes := journal.count()
				c, err := createOn(s, ctx, in)
				if size == 8193 {
					if c != nil || !errors.Is(err, domain.ErrLifecycleInvalid) {
						t.Fatalf("oversized prompt admitted: conversation=%p err=%v", c, err)
					}
					if journal.count() != writes || len(browser.prepares) != 0 || len(browser.verifies) != 0 || len(browser.sent) != 0 || retained.calls != 0 {
						t.Fatal("prompt refusal occurred after journal/browser/retention effects")
					}
					// A valid subsequent admission proves refusal did not fence the owner.
					if next, err := createOn(s, ctx, input("1")); err != nil || next == nil {
						t.Fatalf("refused prompt poisoned admission: conversation=%p err=%v", next, err)
					}
					return
				}
				if err != nil || c == nil {
					t.Fatalf("valid prompt refused: conversation=%p err=%v", c, err)
				}
				if _, err := prepareOn(s, ctx, 100); err != nil {
					t.Fatal(err)
				}
				if err := c.Send(ctx, 100); err != nil {
					t.Fatal(err)
				}
				if len(browser.sent) != 1 || len(browser.verifies) != 1 || len(browser.prepares) != 1 {
					t.Fatalf("adapter calls: prepare=%d verify=%d send=%d", len(browser.prepares), len(browser.verifies), len(browser.sent))
				}
				if got := browser.sent[0].Prompt; len(got) != size || !bytes.Equal([]byte(got), []byte(in.Prompt)) {
					t.Fatalf("Send changed prompt bytes: want=%d got=%d", size, len(got))
				}
				if retained.calls != 0 {
					t.Fatal("Send invented an output result")
				}
			})
		}
	}
}

// An admitted turn whose queueing write is refused stays the caller's: the
// conversation comes back together with the error.
func TestConversationRefusedQueueingKeepsTheAdmittedTurn(t *testing.T) {
	refuseEnqueue := func(j *journalFixture) {
		j.hook = func(w repoport.JournalWrite) {
			if w.Entry.Kind == "enqueue" {
				j.fault = "error"
			}
		}
	}
	t.Run("first", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		refuseEnqueue(j)
		c, err := createOn(s, context.Background(), input("1"))
		if c == nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || len(b.prepares) != 0 || len(b.sent) != 0 {
			t.Fatal(c, err, len(b.prepares), len(b.sent))
		}
		// The lost write fences the owner: a replay stays unknown, not softened.
		// This pins the earlier fence; the refused queueing itself is tested below.
		writes := j.count()
		if again, err := createOn(s, context.Background(), input("1")); again != nil || err != domain.ErrLifecycleUnsettled || j.count() != writes {
			t.Fatal("lost queueing became known on replay", again, err)
		}
	})
	t.Run("followup", func(t *testing.T) {
		s, b, j, _ := conversationOwner(t)
		previous, next := completedFirst(t, s, b)
		prepares, sent := len(b.prepares), len(b.sent)
		refuseEnqueue(j)
		c, err := followOn(s, context.Background(), previous, next)
		if c == nil || !errors.Is(err, domain.ErrLifecycleUnsettled) || len(b.prepares) != prepares || len(b.sent) != sent {
			t.Fatal(c, err, len(b.prepares), len(b.sent))
		}
		writes := j.count()
		if again, err := followOn(s, context.Background(), previous, next); again != nil || err != domain.ErrLifecycleUnsettled || j.count() != writes {
			t.Fatal("lost queueing became known on replay", again, err)
		}
	})
}

// A full queue leaves the turn admitted and unqueued. Nothing will start it, so
// its exact replay answers like the first call until an explicit queueing does.
func TestConversationReplayKeepsTheRefusedQueueing(t *testing.T) {
	for _, kind := range []string{"first", "followup", "authorized"} {
		t.Run(kind, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx := context.Background()
			create := func() (*liveConversation, error) { return createOn(s, ctx, input("1")) }
			if kind == "authorized" {
				guard := sendAuthorizationFunc(func(context.Context, capabilityport.SendCurrent) error { return domain.ErrLifecycleUnavailable })
				create = func() (*liveConversation, error) { return createAuthorized(s, ctx, input("1"), guard) }
			}
			if kind == "followup" {
				previous, next := completedFirst(t, s, b)
				create = func() (*liveConversation, error) { return followOn(s, ctx, previous, next) }
			}
			queued := make([]*liveConversation, turn.MaxPending)
			for n := range queued {
				c, err := createOn(s, ctx, input(fmt.Sprintf("queued-%d", n)))
				if err != nil {
					t.Fatal(n, err)
				}
				queued[n] = c
			}
			c, err := create()
			if c == nil || err != domain.ErrTurnCapacity {
				t.Fatal("full queue accepted the turn", c, err)
			}
			refused := func() {
				t.Helper()
				writes, prepares, sent := j.count(), len(b.prepares), len(b.sent)
				again, err := create()
				if again != c || err != domain.ErrTurnCapacity {
					t.Fatal("replay of an unqueued turn changed its answer", again == c, err)
				}
				if j.count() != writes || len(b.prepares) != prepares || len(b.sent) != sent {
					t.Fatal("replay made an effect", j.count()-writes)
				}
			}
			refused()
			if _, err := cancelOn(s, ctx, queued[0].handle, queued[0].handle.fixed.OperationID); err != nil {
				t.Fatal(err)
			}
			refused() // Free space queues nothing by itself.
			applyOK(t, s, c.handle, enqueue())
			writes := j.count()
			if again, err := create(); again != c || err != nil || j.count() != writes {
				t.Fatal("replay of a queued turn still refused", again == c, err)
			}
		})
	}
}

// unlockGate runs released each time the owner lets its gate go, which covers
// every point where another writer can enter.
type unlockGate struct {
	owner.Gate
	released func()
}

func (g *unlockGate) Unlock() {
	g.Gate.Unlock()
	if f := g.released; f != nil {
		g.released = nil
		f()
		g.released = f
	}
}

func TestConversationReplayNeverSucceedsBeforeTheTurnIsQueued(t *testing.T) {
	for _, kind := range []string{"first", "followup"} {
		t.Run(kind, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx := context.Background()
			operation := input("1").Binding.OperationID
			create := func() (*liveConversation, error) { return createOn(s, ctx, input("1")) }
			if kind == "followup" {
				previous, next := completedFirst(t, s, b)
				operation = next.Binding.OperationID
				create = func() (*liveConversation, error) { return followOn(s, ctx, previous, next) }
			}
			gate := &unlockGate{Gate: s.deps.Gate}
			s.deps.Gate = gate
			held, writing := 0, 0
			gate.released = func() {
				h := s.handles[operation]
				if h == nil {
					return
				}
				view, err := s.queue.Snapshot(h.fixed.Identity())
				if err != nil || view.Phase != turn.Admitted {
					return
				}
				c, err := create()
				if err != domain.ErrLifecycleBusy || c != nil && c != h.conversation {
					t.Fatal("replay of a turn still being queued", c != nil, err)
				}
				if c == nil {
					writing++
				} else {
					held++
				}
			}
			writes := j.count()
			c, err := create()
			gate.released = nil
			if c == nil || err != nil || j.count() != writes+2 {
				t.Fatal("concurrent replay changed the first call", err, j.count()-writes)
			}
			if held == 0 || writing == 0 {
				t.Fatal("a queueing point was not replayed", held, writing)
			}
			if again, err := create(); again != c || err != nil {
				t.Fatal("replay of a queued turn refused", err)
			}
		})
	}
}

// A turn another writer queued meanwhile will start, even if its creator then
// gives up: the replay must not report it as unqueued.
func TestConversationReplayKeepsAnotherWritersQueueing(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	ctx := context.Background()
	other, err := createOn(s, ctx, input("other"))
	if err != nil {
		t.Fatal(err)
	}
	gate := &unlockGate{Gate: s.deps.Gate}
	s.deps.Gate = gate
	operation := input("1").Binding.OperationID
	var held *mutation
	gate.released = func() {
		h := s.handles[operation]
		if h == nil || held != nil || s.pending != nil {
			return
		}
		applyOK(t, s, h, enqueue())
		held, err = s.stage(ctx, other.handle, true, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
			after, err := q.Cancel(other.handle.fixed.Identity(), "cancel-other")
			return repoport.JournalEntry{
				Binding: other.handle.fixed,
				Kind:    "cancel",
				Before:  before,
				After:   after,
				Closed:  true,
			}, err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	c, err := createOn(s, ctx, input("1"))
	gate.released = nil
	if held == nil || c == nil || err != domain.ErrLifecycleUnavailable {
		t.Fatal("creator was not refused by the other write", held != nil, c != nil, err)
	}
	if err := s.commit(ctx, held, true); err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	if again, err := createOn(s, ctx, input("1")); again != c || err != nil || j.count() != writes {
		t.Fatal("queued turn reported as refused", again == c, err)
	}
}

// Two exact calls can both find no turn. Whoever admits second replays the
// first one's turn: it is not a conflict and queues nothing itself.
func TestConversationExactCallOvertakenByItsTwinReplaysIt(t *testing.T) {
	for _, full := range []bool{false, true} {
		s, b, j, _ := conversationOwner(t)
		ctx := context.Background()
		if full {
			for n := range turn.MaxPending {
				if _, err := createOn(s, ctx, input(fmt.Sprintf("queued-%d", n))); err != nil {
					t.Fatal(n, err)
				}
			}
		}
		gate := &unlockGate{Gate: s.deps.Gate}
		s.deps.Gate = gate
		var twin *liveConversation
		var twinErr error
		writes := 0
		gate.released = func() {
			if twin == nil {
				twin, twinErr = createOn(s, ctx, input("1"))
				writes = j.count()
			}
		}
		c, err := createOn(s, ctx, input("1"))
		gate.released = nil
		if twin == nil || c != twin || err != twinErr || full != (err == domain.ErrTurnCapacity) || j.count() != writes || len(b.sent) != 0 {
			t.Fatal("overtaken call did not replay its twin", c == twin, err, twinErr, j.count()-writes)
		}
	}
	s, _, _, _ := conversationOwner(t)
	gate := &unlockGate{Gate: s.deps.Gate}
	s.deps.Gate = gate
	raced := false
	gate.released = func() {
		if !raced {
			raced = true
			other := input("1")
			other.Prompt = "another prompt"
			if _, err := createOn(s, context.Background(), other); err != nil {
				t.Fatal(err)
			}
		}
	}
	c, err := createOn(s, context.Background(), input("1"))
	gate.released = nil
	if c != nil || !errors.Is(err, domain.ErrTurnConflict) {
		t.Fatal("a different call was taken for a replay", err)
	}
}

// Busy with a replay means its creator is still queueing. A creator that gives
// up because another write held the owner must not leave that answer behind.
func TestConversationCreatorThatGaveUpIsNotStillBusy(t *testing.T) {
	s, _, _, _ := conversationOwner(t)
	ctx := context.Background()
	other, err := createOn(s, ctx, input("other"))
	if err != nil {
		t.Fatal(err)
	}
	gate := &unlockGate{Gate: s.deps.Gate}
	s.deps.Gate = gate
	operation := input("1").Binding.OperationID
	var held *mutation
	gate.released = func() {
		h := s.handles[operation]
		if h == nil || held != nil || s.pending != nil {
			return
		}
		held, err = s.stage(ctx, other.handle, true, func(q *turn.Queue, before turn.Snapshot) (repoport.JournalEntry, error) {
			after, err := q.Cancel(other.handle.fixed.Identity(), "cancel-other")
			return repoport.JournalEntry{
				Binding: other.handle.fixed,
				Kind:    "cancel",
				Before:  before,
				After:   after,
				Closed:  true,
			}, err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	c, err := createOn(s, ctx, input("1"))
	gate.released = nil
	if held == nil || c == nil || err != domain.ErrLifecycleUnavailable {
		t.Fatal("creator was not refused by the other write", held != nil, c != nil, err)
	}
	if err := s.commit(ctx, held, true); err != nil {
		t.Fatal(err)
	}
	if again, err := createOn(s, ctx, input("1")); again != c || err != domain.ErrLifecycleUnavailable {
		t.Fatal("replay still promises that the turn is being queued", err)
	}
}

func goldenIntent() (turn.TurnBinding, conversation.Target) {
	binding := turn.TurnBinding{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
		SessionID:         "session",
		TaskID:            "task",
		TaskEpoch:         9007199254740993,
		ParticipantID:     "participant",
		TurnID:            "turn",
		OperationID:       "operation",
		TurnGeneration:    3,
	}
	target := conversation.Target{
		Required:           selection.RequiredControls{Model: true},
		Mode:               conversation.OwnedSaved,
		ConversationID:     "a<b>&c\u2028ж",
		PreviousUserTurnID: "user",
		PreviousReplyID:    "reply",
		Selection: selection.Selection{
			Provider:  "farol",
			Alias:     "chatgpt",
			AccountID: "account",
			ModelID:   "model",
			Effort:    "low",
		},
	}
	return binding, target
}

// The queued-turn identity is the digest of exactly these bytes.
func TestIntentDigestInputBytes(t *testing.T) {
	const want = `{"Version":1,"Binding":{"ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":9007199254740993,"ParticipantID":"participant","TurnID":"turn","OperationID":"operation","TurnGeneration":3},"Target":{"Required":{"Model":true,"Effort":false,"Mode":false,"Connector":false},"Mode":"owned-saved","ConversationID":"a\u003cb\u003e\u0026c\u2028ж","PreviousUserTurnID":"user","PreviousReplyID":"reply","Selection":{"Provider":"farol","Alias":"chatgpt","AccountID":"account","ModelID":"model","Effort":"low","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"Resolution":{"RequestedAlias":"","RequestedExecutor":"","RequestedEffort":"","RequestedMode":"","Resolved":{"Provider":"","Alias":"","AccountID":"","ModelID":"","Effort":"","Mode":"","ToolsEnabled":false,"ConnectorID":"","ConnectorGrantID":""},"ConfigSHA256":"","TranslationID":""}},"Prompt":"say \u003c\u0026\u003e \u2028 проверка"}`
	binding, target := goldenIntent()
	s := &Capability{deps: Deps{Codec: lifecyclerepo.Codec{}}}
	got, err := s.intentDigest(binding, target, "say <&> \u2028 проверка")
	encoded, encodeErr := lifecyclerepo.Codec{}.EncodeTurnIntent(repoport.EncodeTurnIntentParams{
		Binding: binding,
		Target:  target,
		Prompt:  "say <&> \u2028 проверка",
	})
	if err != nil || encodeErr != nil || string(encoded) != want || got != hexdigest.Of([]byte(want)) {
		t.Fatalf("changed bytes: Intent %s %v %v", encoded, err, encodeErr)
	}
}

func TestConversationsAdmitPrepareAndFollow(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, ctx := s, context.Background()
	in := input("1")
	first, err := c.Create(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if binding, err := c.PrepareNext(ctx, 100); err != nil || *binding != in.Binding {
		t.Fatal(binding, err)
	}
	b.events = observations("user-1", "reply-1", "pear")
	if err := first.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		if err := first.Observe(ctx, 100); err != nil {
			t.Fatal(err)
		}
	}
	result, err := first.Result(ctx)
	if err != nil || result.Text != "pear" {
		t.Fatal(result, err)
	}
	if err := first.WithConversation(ctx, func(conversation.State) error { return errors.New("inspected") }); err == nil || err.Error() != "inspected" {
		t.Fatal(err)
	}
	if frames, err := first.Events(ctx, 0); err != nil || len(frames) == 0 {
		t.Fatal(frames, err)
	}
	other := in.Binding
	other.ParticipantID = "another"
	if err := first.AcknowledgeResult(ctx, capabilityport.AcknowledgeResultParams{
		Binding:  other,
		ResultID: result.ResultID,
	}); err != domain.ErrTurnCorrelation {
		t.Fatal("wrong participant acknowledged the answer", err)
	}
	if held, err := first.Result(ctx); err != nil || held.Acknowledged || held.Text != result.Text {
		t.Fatal(held, err)
	}
	if err := first.AcknowledgeResult(ctx, capabilityport.AcknowledgeResultParams{
		Binding:  in.Binding,
		ResultID: result.ResultID,
	}); err != nil {
		t.Fatal(err)
	}
	second, err := c.Follow(ctx, capabilityport.FollowParams{
		Previous: first,
		Input:    followInput(),
	})
	if err != nil || second == nil {
		t.Fatal(second, err)
	}
	if binding, err := c.PrepareNext(ctx, 100); err != nil || *binding != followInput().Binding {
		t.Fatal(binding, err)
	}
}

// An absent conversation must read as absent: a typed nil would be retained.
func TestARefusedAdmissionReturnsNoConversation(t *testing.T) {
	s, _, _, _ := conversationOwner(t)
	c, ctx := s, context.Background()
	previous, err := c.Create(ctx, input("1"))
	if err != nil {
		t.Fatal(err)
	}
	var none conversation.Input
	if live, err := c.Create(ctx, none); live != nil || err == nil {
		t.Fatal(live, err)
	}
	if live, err := c.CreateAuthorized(ctx, capabilityport.CreateAuthorizedParams{
		Input:         input("2"),
		Authorization: nil,
	}); live != nil || err == nil {
		t.Fatal(live, err)
	}
	if live, err := c.Follow(ctx, capabilityport.FollowParams{
		Previous: previous,
		Input:    none,
	}); live != nil || err == nil {
		t.Fatal(live, err)
	}
}
