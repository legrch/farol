package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// These tests reuse CPU-only journal/browser fixtures. They qualify neither
// live Computer disclosure, provider IO, durable storage nor nonempty restart.
func TestReadIntentPromotionRetainsActualOwnerThroughUsefulResultAndFollow(t *testing.T) {
	s, b, j, retained := conversationOwner(t)
	ctx, i := context.Background(), input("1")
	h := admit(t, s, "1")
	admission := j.writes[0]
	j.hook = func(w repo.JournalWrite) {
		if w.Entry.Kind != "promote-conversation" || w.Entry.Binding != h.fixed || w.Entry.Before.Phase != turn.Admitted || w.Entry.After.Phase != turn.Pending {
			t.Fatal("promotion is not one correlated transition", w)
		}
		if h.conversation != nil || h.prompt != "" || h.frames != nil || h.target != (conversation.Target{}) || h.digest != intentDigest {
			t.Fatal("conversation published before receipt")
		}
		expectUnavailable(t, h)
	}
	c, err := promoteOn(s, ctx, h, i)
	if err != nil || c.handle != h || s.handles[i.Binding.OperationID] != h || j.count() != 2 || j.writes[0] != admission || len(b.prepares)+len(b.sent)+len(b.verifies) != 0 {
		t.Fatal("promotion replaced identity/admission or performed IO", c, err)
	}
	j.hook = nil
	expectCurrent(t, h, true)
	canonical, err := s.intentDigest(i.Binding, c.target, i.Prompt)
	if err != nil || h.digest != canonical || j.writes[1].Entry.IntentDigest != canonical || canonical == intentDigest || c.input.Prompt != "" || h.prompt != i.Prompt || c.root.latest != c {
		t.Fatal("canonical intent not published", err)
	}
	// Queue's digest is still ONLY the original admission deduplication key.
	if _, err := s.queue.Clone().Admit(identity(i.Binding), intentDigest); err != nil {
		t.Fatal("original queue admission was rewritten", err)
	}
	if _, err := s.queue.Clone().Admit(identity(i.Binding), canonical); !errors.Is(err, turn.Conflict) {
		t.Fatal("conversation digest reinterpreted initial admission", err)
	}
	writes := j.count()
	for n := 0; n < 2; n++ {
		replay, err := promoteOn(s, ctx, h, i)
		if err != nil || replay != c || j.count() != writes {
			t.Fatal("duplicate promotion mutated", err)
		}
	}
	prepared, err := prepareOn(s, ctx, 100)
	if err != nil || prepared.Lease.Identity != browserLease(turn.Reservation{Identity: identity(i.Binding)}).Identity {
		t.Fatal(prepared, err)
	}
	b.events = observations("user-1", "reply-1", "useful fixture answer")
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	early, err := c.Events(ctx, 0)
	if err != nil || len(early) != 4 || !strings.Contains(string(early[3].Data), "useful fixture answer") {
		t.Fatal("no useful incremental output", early, err)
	}
	observeOK(t, c)
	r, err := c.Result(ctx)
	if err != nil || !r.Complete || r.Binding != i.Binding || r.Text != "useful fixture answer" || retained.calls != 1 || h.fixed != i.Binding {
		t.Fatal("result lost read owner", r, err)
	}
	if b.sent[0].IntentDigest != canonical || b.sent[0].Prompt != i.Prompt || b.sent[0].Binding.Lease.Identity != browserLease(turn.Reservation{Identity: identity(i.Binding)}).Identity {
		t.Fatal("Send lost promoted intent")
	}
	if err := c.Acknowledge(ctx, r.ResultID); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	writes = j.count()
	if replay, err := promoteOn(s, ctx, h, i); err != nil || replay != c || j.count() != writes {
		t.Fatal("completed promotion did not observe same result", err)
	}
	next, err := followOn(s, ctx, c, followInput())
	if err != nil || next.previous != c || next.target.ConversationID != r.ProviderConversationID || next.target.PreviousReplyID != r.ProviderReplyID || next.root != c {
		t.Fatal("follow lost conversation ownership", next, err)
	}
	raw, err := json.Marshal(j.writes)
	if err != nil || strings.Contains(string(raw), i.Prompt) || strings.Contains(string(raw), r.Text) {
		t.Fatal("private content entered journal", err)
	}
}

func TestReadIntentPromotionRejectsChangedFullIntent(t *testing.T) {
	for _, change := range []struct {
		name  string
		apply func(*capability.ConversationInput)
	}{
		{"prompt", func(i *capability.ConversationInput) { i.Prompt += " changed" }},
		{"selection", func(i *capability.ConversationInput) { i.Selection.ModelID = "other" }},
		{"required", func(i *capability.ConversationInput) { i.Required.Effort = false }},
		{"resolution", func(i *capability.ConversationInput) {
			i.Resolution = selection.ModelResolution{RequestedAlias: "chatgpt", RequestedExecutor: "farol", Resolved: i.Selection, ConfigSHA256: strings.Repeat("b", 64), TranslationID: "configured"}
		}},
		{"binding", func(i *capability.ConversationInput) { i.Binding.ParticipantID = "other" }},
	} {
		t.Run(change.name, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			h := admit(t, s, "1")
			i := input("1")
			c, err := promoteOn(s, context.Background(), h, i)
			if err != nil {
				t.Fatal(err)
			}
			writes := j.count()
			change.apply(&i)
			if got, err := promoteOn(s, context.Background(), h, i); got != nil || err == nil || j.count() != writes || h.conversation != c || len(b.sent) != 0 {
				t.Fatal("changed intent accepted", got, err)
			}
		})
	}
}

func TestReadIntentPromotionRefusesInvalidInputAndMissingCapabilities(t *testing.T) {
	for _, change := range []struct {
		name  string
		apply func(*Service, *capability.ConversationInput)
	}{
		{"empty prompt", func(_ *Service, i *capability.ConversationInput) { i.Prompt = "" }},
		{"large prompt", func(_ *Service, i *capability.ConversationInput) { i.Prompt = strings.Repeat("x", PromptBytesLimit+1) }},
		{"invalid UTF8", func(_ *Service, i *capability.ConversationInput) { i.Prompt = string([]byte{0xff}) }},
		{"selection", func(_ *Service, i *capability.ConversationInput) { i.Selection.Provider = "other" }},
		{"required", func(_ *Service, i *capability.ConversationInput) { i.Required.Mode = true }},
		{"resolution", func(_ *Service, i *capability.ConversationInput) { i.Resolution.TranslationID = "incomplete" }},
		{"digester", func(s *Service, _ *capability.ConversationInput) { s.deps.IntentDigests = nil }},
		{"verified browser", func(s *Service, _ *capability.ConversationInput) { s.deps.Browser = &browserFixture{} }},
		{"retention budget", func(s *Service, _ *capability.ConversationInput) { s.deps.ResultBytesLimit = OutputBytesLimit - 1 }},
	} {
		t.Run(change.name, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			h, i := admit(t, s, "1"), input("1")
			change.apply(s, &i)
			if c, err := promoteOn(s, context.Background(), h, i); c != nil || err == nil || j.count() != 1 || h.conversation != nil || len(b.prepares)+len(b.sent) != 0 {
				t.Fatal("invalid promotion mutated", c, err)
			}
		})
	}
}

func TestReadIntentPromotionRefusesForeignStaleAndNonBareHandles(t *testing.T) {
	for _, state := range []string{"foreign", "stale", "cancelled", "queued", "reserved", "sent", "result", "outstanding", "frozen"} {
		t.Run(state, func(t *testing.T) {
			s, _, j, _ := conversationOwner(t)
			h := admit(t, s, "1")
			switch state {
			case "foreign":
				other, _, _, _ := conversationOwner(t)
				h = admit(t, other, "1")
			case "stale":
				copy := *h
				h = &copy
			case "cancelled":
				if _, err := cancelOn(s, context.Background(), h, "cancel"); err != nil {
					t.Fatal(err)
				}
			case "queued":
				applyOK(t, s, h, Change{Action: Enqueue})
			case "reserved":
				prepared(t, s, h)
			case "sent":
				running(t, s, h)
			case "result":
				binding := running(t, s, h)
				if _, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "completed-read", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("read result")); err != nil {
					t.Fatal(err)
				}
			case "outstanding":
				h.unresolvedCallID = "call"
			case "frozen":
				if err := freezeOn(s, context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			writes := j.count()
			if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || err == nil || j.count() != writes {
				t.Fatal("non-bare handle promoted", c, err)
			}
		})
	}
}

func TestReadIntentPromotionUnknownReceiptNeverPublishesOrRetries(t *testing.T) {
	for _, fault := range []string{"error", "nil", "revision", "scope", "entry", "cancelled context"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			h := admit(t, s, "1")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if fault == "cancelled context" {
				j.hook = func(repo.JournalWrite) { cancel() }
			} else {
				j.fault = fault
			}
			if c, err := promoteOn(s, ctx, h, input("1")); c != nil || err == nil {
				t.Fatal(c, err)
			}
			if h.conversation != nil || h.prompt != "" || h.frames != nil || h.digest != intentDigest {
				t.Fatal("unknown published conversation")
			}
			expectUnavailable(t, h)
			writes := j.count()
			j.hook, j.fault = nil, ""
			if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, Unsettled) || j.count() != writes {
				t.Fatal("unknown promotion retried", c, err)
			}
			if err := withdrawOn(s, context.Background(), h); !errors.Is(err, Unsettled) || j.count() != writes || len(b.prepares)+len(b.sent) != 0 {
				t.Fatal("unknown withdrawn", err)
			}
		})
	}
}

func TestReadIntentCancellationFencesLatePromotion(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	h := admit(t, s, "1")
	entered, release := make(chan struct{}), make(chan struct{})
	j.hook = func(repo.JournalWrite) { close(entered); <-release }
	done := make(chan error, 1)
	go func() { _, err := promoteOn(s, context.Background(), h, input("1")); done <- err }()
	<-entered
	if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, Busy) {
		t.Fatal("pending promotion replay", err)
	}
	if err := withdrawOn(s, context.Background(), h); !errors.Is(err, Busy) {
		t.Fatal("pending withdrawal", err)
	}
	if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, Unsettled) {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; !errors.Is(err, Unsettled) || h.conversation != nil || !h.closed || j.count() != 2 {
		t.Fatal("late promotion reopened owner", err)
	}
	expectUnavailable(t, h)
}

func TestReadIntentWithdrawalKnownCancelAckAndDuplicate(t *testing.T) {
	s, b, j, retained := conversationOwner(t)
	h := admit(t, s, "1")
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := withdrawOn(s, context.Background(), h); err != nil {
		t.Fatal(err)
	}
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil || !view.HasResult || view.Phase != turn.Cancelled || view.Result.Code != "NOT_DISPATCHED" || view.Result.Outcome != turn.CancelledOutcome || !view.DeliveryAcknowledged || !view.LifecycleSettled || view.Reserved || h.ackRevision != 3 || j.count() != 3 {
		t.Fatal("withdrawal lacks known Cancel and business ACK", view, err)
	}
	if j.writes[1].Entry.Kind != "cancel" || j.writes[2].Entry.Kind != "acknowledge" || retained.calls != 0 || len(b.prepares)+len(b.sent) != 0 {
		t.Fatal("unexpected withdrawal effect")
	}
	expectCurrent(t, h, false)
	if err := withdrawOn(s, context.Background(), h); err != nil || j.count() != 3 {
		t.Fatal("known duplicate withdrawal mutated", err)
	}
}

func TestReadIntentWithdrawalRefusesOtherOwnersAndNonBareTurns(t *testing.T) {
	for _, state := range []string{"foreign", "stale", "promoted", "queued", "sent", "completed", "cancelled"} {
		t.Run(state, func(t *testing.T) {
			s, _, j, _ := conversationOwner(t)
			h := admit(t, s, "1")
			switch state {
			case "foreign":
				other, _, _, _ := conversationOwner(t)
				h = admit(t, other, "1")
			case "stale":
				copy := *h
				h = &copy
			case "promoted":
				if _, err := promoteOn(s, context.Background(), h, input("1")); err != nil {
					t.Fatal(err)
				}
			case "queued":
				applyOK(t, s, h, Change{Action: Enqueue})
			case "sent":
				running(t, s, h)
			case "completed":
				binding := running(t, s, h)
				if _, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "read", Outcome: turn.Completed, Code: "COMPLETED"}, nil); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				if _, err := cancelOn(s, context.Background(), h, h.fixed.OperationID); err != nil {
					t.Fatal(err)
				}
			}
			writes := j.count()
			if err := withdrawOn(s, context.Background(), h); err == nil || j.count() != writes {
				t.Fatal("withdrawal changed non-bare turn", err)
			}
		})
	}
}

func TestReadIntentWithdrawalUnknownCancelOrAckCannotRetry(t *testing.T) {
	for _, kind := range []string{"cancel", "acknowledge"} {
		for _, fault := range []string{"error", "nil", "entry", "cancelled context"} {
			t.Run(kind+"/"+fault, func(t *testing.T) {
				s, _, j, _ := conversationOwner(t)
				h := admit(t, s, "1")
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				j.hook = func(w repo.JournalWrite) {
					if w.Entry.Kind == kind {
						if fault == "cancelled context" {
							cancel()
						} else {
							j.fault = fault
						}
					}
				}
				if err := withdrawOn(s, ctx, h); err == nil {
					t.Fatal("unknown withdrawal succeeded")
				}
				expectUnavailable(t, h)
				writes := j.count()
				j.hook, j.fault = nil, ""
				if err := withdrawOn(s, context.Background(), h); !errors.Is(err, Unsettled) || j.count() != writes {
					t.Fatal("unknown withdrawal retried", err)
				}
				if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, Unsettled) || j.count() != writes {
					t.Fatal("unknown withdrawal promoted", err)
				}
			})
		}
	}
}

func TestReadIntentWithdrawalPendingRejectsMutationReplay(t *testing.T) {
	for _, kind := range []string{"cancel", "acknowledge"} {
		t.Run(kind, func(t *testing.T) {
			s, _, j, _ := conversationOwner(t)
			h := admit(t, s, "1")
			entered, release := make(chan struct{}), make(chan struct{})
			j.hook = func(w repo.JournalWrite) {
				if w.Entry.Kind == kind {
					close(entered)
					<-release
				}
			}
			done := make(chan error, 1)
			go func() { done <- withdrawOn(s, context.Background(), h) }()
			<-entered
			expectUnavailable(t, h)
			writes := j.count()
			if err := withdrawOn(s, context.Background(), h); !errors.Is(err, Busy) || j.count() != writes {
				t.Fatal("pending withdrawal replayed", err)
			}
			if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, Busy) || j.count() != writes {
				t.Fatal("pending withdrawal promoted", err)
			}
			close(release)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if err := withdrawOn(s, context.Background(), h); err != nil || j.count() != 3 {
				t.Fatal("known terminal replay mutated", err)
			}
		})
	}
}

type readIntentDigestFixture struct {
	value string
	err   error
}

func (f readIntentDigestFixture) Digest([]byte) (string, error) { return f.value, f.err }

func TestReadIntentPromotionRefusesBrokenInjectedDigest(t *testing.T) {
	for _, digester := range []readIntentDigestFixture{{err: errors.New("fixture digest failure")}, {value: ""}, {value: strings.Repeat("A", 64)}, {value: strings.Repeat("a", 63)}} {
		s, _, j, _ := conversationOwner(t)
		h := admit(t, s, "1")
		s.deps.IntentDigests = digester
		if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, Invalid) || j.count() != 1 || h.conversation != nil {
			t.Fatal("broken digest admitted", c, err)
		}
	}
}

func TestReadIntentPromotionAcceptsExactUTF8PromptByteLimit(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	h, i := admit(t, s, "1"), input("1")
	i.Prompt = strings.Repeat("é", PromptBytesLimit/2)
	if c, err := promoteOn(s, context.Background(), h, i); err != nil || c == nil || j.count() != 2 || h.prompt != i.Prompt {
		t.Fatal("exact valid byte limit refused", err)
	}
}

func TestReadIntentPromotionCannotReinterpretOrdinaryCreateAsDuplicate(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	i := input("1")
	c, err := createOn(s, context.Background(), i)
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	if got, err := promoteOn(s, context.Background(), c.handle, i); got != nil || !errors.Is(err, turn.Transition) || j.count() != writes || c.handle.readPromoted {
		t.Fatal("ordinary Create became promotion replay", got, err)
	}
}

// CPU-only scheduling seam: callbacks run outside the actual owner mutex. The
// unlock selector runs under it, so tests can target a known publication edge.
type readIntentInterleaveGate struct {
	sync.Mutex
	beforeLock  func()
	afterUnlock func() func()
}

func (g *readIntentInterleaveGate) Lock() {
	g.Mutex.Lock()
	if hook := g.beforeLock; hook != nil {
		g.beforeLock = nil
		g.Mutex.Unlock()
		hook()
		g.Mutex.Lock()
	}
}

func (g *readIntentInterleaveGate) Unlock() {
	var hook func()
	if g.afterUnlock != nil {
		hook = g.afterUnlock()
	}
	g.Mutex.Unlock()
	if hook != nil {
		hook()
	}
}

func TestReadIntentWithdrawalKeepsWriterBetweenKnownCancelAndACK(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	g := &readIntentInterleaveGate{}
	s.deps.Gate = g
	ctx := context.Background()
	if _, err := createOn(s, ctx, input("2")); err != nil {
		t.Fatal(err)
	}
	h := admit(t, s, "1")
	cancelRevision := s.revision + 1
	reserveEntered, reserveRelease := make(chan struct{}), make(chan struct{})
	prepareDone := make(chan error, 1)
	j.hook = func(w repo.JournalWrite) {
		if w.Entry.Kind == "reserve" {
			close(reserveEntered)
			<-reserveRelease
		}
	}
	interleaved, stoleWriter := false, false
	var prepareErr error
	g.afterUnlock = func() func() {
		if s.revision != cancelRevision {
			return nil
		}
		g.afterUnlock = nil
		return func() {
			interleaved = true
			go func() { _, err := prepareOn(s, ctx, 100); prepareDone <- err }()
			select {
			case <-reserveEntered:
				stoleWriter = true
			case prepareErr = <-prepareDone:
			}
		}
	}
	err := withdrawOn(s, ctx, h)
	close(reserveRelease)
	if stoleWriter {
		prepareErr = <-prepareDone
	}
	if err != nil || !interleaved || stoleWriter || !errors.Is(prepareErr, Busy) {
		t.Fatalf("cancel-to-ACK writer gap: withdrawal=%v interleaved=%v stolen=%v prepare=%v", err, interleaved, stoleWriter, prepareErr)
	}
	if j.count() != int(cancelRevision+1) || j.writes[cancelRevision-1].Entry.Kind != "cancel" || j.writes[cancelRevision].Entry.Kind != "acknowledge" || h.ackRevision != cancelRevision+1 {
		t.Fatal("withdrawal did not retain consecutive known cancel/ACK commits")
	}
	if err := withdrawOn(s, ctx, h); err != nil {
		t.Fatal("known duplicate did not settle", err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal("writer not released after ACK", err)
	}
}

// sendPermitted is the consumer check of a turn that may be sent.
func sendPermitted(ctx context.Context, current capability.SendCurrent) error {
	return current.WithCurrent(ctx, func(turn.TurnBinding) error { return nil })
}

// A consumer that never confirms its promotion leaves it outside the queue, so
// every preparation belongs to the conversation that was queued for it, whether
// that was before or after the unconfirmed promotion.
func TestReadIntentUnconfirmedPromotionNeverTakesAnotherPreparation(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx := context.Background()
	h := admit(t, s, "1")
	earlier, err := createOn(s, ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
	if err != nil || j.count() != writes {
		t.Fatal("stage wrote", err)
	}
	later, err := createOn(s, ctx, input("3"))
	if err != nil {
		t.Fatal(err)
	}
	for n, own := range []*Conversation{earlier, later} {
		prepared, err := prepareOn(s, ctx, 100)
		if err != nil || prepared.Lease.Identity.OperationID != own.handle.fixed.OperationID || int(prepared.Lease.SlotOrdinal) != n+1 {
			t.Fatal("preparation taken by another turn", n, prepared, err)
		}
		if named, err := ownerOn(s, ctx, *prepared); err != nil || named != own.handle.fixed {
			t.Fatal(named, err)
		}
	}
	if _, err := prepareOn(s, ctx, 100); !errors.Is(err, turn.NotFound) {
		t.Fatal("an unconfirmed turn was reserved", err)
	}
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil || view.Phase != turn.Admitted || view.Reserved || view.HasResult {
		t.Fatal(view, err)
	}
	if err := staged.Send(ctx, 100); !errors.Is(err, turn.Transition) || len(b.sent) != 0 || len(b.prepares) != 2 {
		t.Fatal("staged turn sent", err, b.sent)
	}
}

func TestReadIntentStagedTurnTakesNoOtherTransition(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx, i := context.Background(), input("1")
	h := admit(t, s, "1")
	staged, err := stageConversation(ctx, s, h, i, sendPermitted)
	if err != nil {
		t.Fatal(err)
	}
	expectCurrent(t, h, true)
	writes := j.count()
	if again, err := stageConversation(ctx, s, h, i, sendPermitted); err != nil || again != staged {
		t.Fatal("exact stage replay", again, err)
	}
	changed := i
	changed.Prompt = "other"
	for name, replay := range map[string]func() (*Conversation, error){
		"changed input": func() (*Conversation, error) { return stageConversation(ctx, s, h, changed, sendPermitted) },
		"unguarded":     func() (*Conversation, error) { return promoteOn(s, ctx, h, i) },
		"second create": func() (*Conversation, error) { return createOn(s, ctx, i) },
	} {
		if c, err := replay(); c != nil || !errors.Is(err, turn.Conflict) {
			t.Fatal(name, c, err)
		}
	}
	if _, err := admitOn(s, ctx, h.fixed, strings.Repeat("b", 64)); !errors.Is(err, turn.Conflict) {
		t.Fatal("second admission in its place", err)
	}
	for name, move := range map[string]func() error{
		"enqueue": func() error { _, err := applyOn(s, ctx, h, Change{Action: Enqueue}); return err },
		"raw send": func() error {
			_, err := sendOn(s, ctx, h, "other prompt", 100, "failure")
			return err
		},
		"send":            func() error { return staged.Send(ctx, 100) },
		"raw cancel":      func() error { _, err := cancelOn(s, ctx, h, "cancelled"); return err },
		"withdraw":        func() error { return withdrawOn(s, ctx, h) },
		"resume":          func() error { _, err := applyOn(s, ctx, h, Change{Action: Resume}); return err },
		"acknowledge":     func() error { return staged.Acknowledge(ctx, "operation-1") },
		"events":          func() error { _, err := staged.Events(ctx, 0); return err },
		"acknowledge one": func() error { _, err := staged.AcknowledgeFrame(ctx, 1); return err },
	} {
		if err := move(); !errors.Is(err, turn.Transition) {
			t.Fatal(name, err)
		}
	}
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil || view.Phase != turn.Admitted || view.HasResult || h.closed || s.unknown || j.count() != writes || len(b.prepares)+len(b.verifies)+len(b.sent) != 0 {
		t.Fatal("a refusal moved or fenced the staged turn", view, err)
	}

	if err := staged.Confirm(ctx, keepPromotion); err != nil || j.count() != writes+1 || j.writes[writes].Entry.Kind != "promote-conversation" || j.writes[writes].Entry.IntentDigest != h.digest || h.staged != nil {
		t.Fatal("confirm", err)
	}
	if err := staged.Confirm(ctx, keepPromotion); err != nil || j.count() != writes+1 {
		t.Fatal("confirm repeated its write", err)
	}
	if again, err := stageConversation(ctx, s, h, i, sendPermitted); err != nil || again != staged || j.count() != writes+1 {
		t.Fatal("confirmed replay lost its handle", again, err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	if err := staged.Send(ctx, 100); err != nil || len(b.sent) != 1 || b.sent[0].Prompt != i.Prompt {
		t.Fatal("confirmed turn did not send", err, b.sent)
	}
}

func TestReadIntentStagedTurnKeepsRetirementUnsettled(t *testing.T) {
	s, _, _, _ := conversationOwner(t)
	if _, err := stageConversation(context.Background(), s, admit(t, s, "1"), input("1"), sendPermitted); err != nil {
		t.Fatal(err)
	}
	journal := &retirementJournal{}
	s.deps.Journal = journal
	if proof, err := retired(s, context.Background()); proof != nil || !errors.Is(err, Unsettled) || journal.retireCalls != 0 {
		t.Fatal("retired over a staged turn", err)
	}
}

func TestReadIntentStageNeedsItsCheckAndItsOwner(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	ctx := context.Background()
	h := admit(t, s, "1")
	if c, err := stageConversation(ctx, s, h, input("1"), nil); c != nil || !errors.Is(err, Invalid) || h.staged != nil {
		t.Fatal("unguarded stage", err)
	}
	created, err := createOn(s, ctx, input("2"))
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	if err := created.Confirm(ctx, keepPromotion); !errors.Is(err, turn.Transition) {
		t.Fatal("an ordinary conversation was confirmed", err)
	}
	staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
	if err != nil {
		t.Fatal(err)
	}
	if err := staged.Confirm(ctx, nil); !errors.Is(err, Invalid) || h.staged == nil {
		t.Fatal("unanswerable confirmation", err)
	}
	forged := *staged
	if err := forged.Confirm(ctx, keepPromotion); !errors.Is(err, turn.Transition) {
		t.Fatal("a copy was confirmed", err)
	}
	var absent *Conversation
	if err := absent.Confirm(ctx, keepPromotion); !errors.Is(err, Invalid) || j.count() != writes {
		t.Fatal(err)
	}
}

func TestReadIntentConfirmRefusalsWriteNothing(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		arrange func(*Service)
		ctx     context.Context
		want    error
	}{
		"caller left": {func(*Service) {}, cancelled, Cancelled},
		"frozen": {func(s *Service) {
			if err := freezeOn(s, context.Background()); err != nil {
				t.Fatal(err)
			}
		}, context.Background(), Frozen},
		"writer busy": {func(s *Service) { s.pending = &mutation{} }, context.Background(), Busy},
	} {
		s, _, j, _ := conversationOwner(t)
		h := admit(t, s, "1")
		staged, err := stageConversation(context.Background(), s, h, input("1"), sendPermitted)
		if err != nil {
			t.Fatal(err)
		}
		writes := j.count()
		c.arrange(s)
		asked := func() bool { t.Error(name, "asked without a write"); return true }
		if err := staged.Confirm(c.ctx, asked); !errors.Is(err, c.want) || j.count() != writes || s.unknown || h.conversation != nil {
			t.Fatal(name, err)
		}
	}
}

func TestReadIntentLostConfirmationStaysFencedAndIsNeverRepeated(t *testing.T) {
	for _, fault := range []string{"queueing error", "queueing nil", "cancel error", "cancel nil", "fenced kept", "fenced refused"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			ctx := context.Background()
			h := admit(t, s, "1")
			other, err := createOn(s, ctx, input("2"))
			if err != nil {
				t.Fatal(err)
			}
			staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
			if err != nil {
				t.Fatal(err)
			}
			live := func() bool { return false }
			switch fault {
			case "queueing error":
				j.fault = "error"
			case "queueing nil":
				j.fault = "nil"
			case "cancel error":
				live = func() bool { j.fault = "error"; return false }
			case "cancel nil":
				live = func() bool { j.fault = "nil"; return false }
			default:
				// Another conversation's Cancel overtakes the held writer.
				live = func() bool {
					if _, err := cancelOn(s, ctx, other.handle, other.handle.fixed.OperationID); !errors.Is(err, Unsettled) {
						t.Error(err)
					}
					return fault == "fenced kept"
				}
			}
			if err := staged.Confirm(ctx, live); !errors.Is(err, Unsettled) {
				t.Fatal("lost write confirmed", err)
			}
			writes := j.count()
			j.fault = ""
			if err := staged.Confirm(ctx, keepPromotion); !errors.Is(err, Unsettled) || j.count() != writes || h.conversation != nil {
				t.Fatal("lost write repeated", err)
			}
			if _, err := cancelOn(s, ctx, h, h.fixed.OperationID); !errors.Is(err, Unsettled) || j.count() != writes {
				t.Fatal("unknown owner answered a transition", err)
			}
			if _, err := prepareOn(s, ctx, 100); !errors.Is(err, Unsettled) || len(b.prepares) != 0 {
				t.Fatal(err)
			}
		})
	}
}

func TestReadIntentCreateUsesSnapshotBeforePromotionAtUnlock(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	g := &readIntentInterleaveGate{}
	s.deps.Gate = g
	h, i := admit(t, s, "1"), input("1")
	var promoted *Conversation
	var promotionErr error
	g.afterUnlock = func() func() {
		g.afterUnlock = nil
		return func() { promoted, promotionErr = promoteOn(s, context.Background(), h, i) }
	}
	c, err := createOn(s, context.Background(), i)
	if !errors.Is(err, turn.Conflict) || c != nil || promotionErr != nil || promoted == nil || j.count() != 2 {
		t.Fatal("Create read promotion fields after releasing Gate", c, err, promotionErr)
	}
	if duplicate, err := createOn(s, context.Background(), i); err != nil || duplicate != promoted || j.count() != 2 {
		t.Fatal("known duplicate lost coherent snapshot", err)
	}
}

func TestReadIntentSendValidatesPromotionSnapshotInsideStage(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	g := &readIntentInterleaveGate{}
	s.deps.Gate = g
	h, i := admit(t, s, "1"), input("1")
	var promotionErr, prepareErr error
	g.beforeLock = func() {
		_, promotionErr = promoteOn(s, context.Background(), h, i)
		_, prepareErr = prepareOn(s, context.Background(), 100)
	}
	view, err := sendOn(s, context.Background(), h, "crossed prompt", 100, "failure")
	if promotionErr != nil || prepareErr != nil || !errors.Is(err, Mismatch) || view != nil || len(b.sent) != 0 || len(b.verifies) != 0 || j.count() != 4 {
		t.Fatal("Send missed promotion before protected stage", view, err, promotionErr, prepareErr)
	}
	if err := h.conversation.Send(context.Background(), 100); err != nil || len(b.sent) != 1 || b.sent[0].Prompt != i.Prompt || b.sent[0].IntentDigest != h.digest {
		t.Fatal("exact promoted Send no longer works", err)
	}
}

func TestReadIntentCreateAndSendRaceWithPromotion(t *testing.T) {
	for n := 0; n < 64; n++ {
		s, b, j, _ := conversationOwner(t)
		h, i := admit(t, s, "1"), input("1")
		start := make(chan struct{})
		var wg sync.WaitGroup
		var promoted, created *Conversation
		var promotionErr, createErr, sendErr error
		wg.Add(3)
		go func() {
			defer wg.Done()
			<-start
			promoted, promotionErr = promoteOn(s, context.Background(), h, i)
		}()
		go func() { defer wg.Done(); <-start; created, createErr = createOn(s, context.Background(), i) }()
		go func() {
			defer wg.Done()
			<-start
			_, sendErr = sendOn(s, context.Background(), h, "crossed prompt", 100, "failure")
		}()
		close(start)
		wg.Wait()
		if promotionErr != nil || promoted == nil || (createErr == nil && created != promoted) || (createErr != nil && !errors.Is(createErr, Busy) && !errors.Is(createErr, turn.Conflict)) || sendErr == nil || len(b.sent) != 0 || j.count() != 2 {
			t.Fatal("concurrent promotion lost coherent owner", promotionErr, createErr, sendErr)
		}
	}
}

// Confirm asks its consumer between the queueing write and publication, with
// the writer held and the gate free. Either answer is final: no preparation ever
// sees a turn that was refused.
func TestReadIntentConfirmHoldsTheWriterUntilItsConsumerAnswers(t *testing.T) {
	for name, keep := range map[string]bool{"kept": true, "refused": false} {
		t.Run(name, func(t *testing.T) {
			s, _, j, _ := conversationOwner(t)
			ctx := context.Background()
			h := admit(t, s, "1")
			earlier, err := createOn(s, ctx, input("2"))
			if err != nil {
				t.Fatal(err)
			}
			staged, err := stageConversation(ctx, s, h, input("1"), sendPermitted)
			if err != nil {
				t.Fatal(err)
			}
			writes, asked := j.count(), 0
			live := func() bool {
				asked++
				if j.count() != writes+1 {
					t.Error("asked before the queueing was written")
				}
				// A held gate would deadlock here.
				if _, err := prepareOn(s, ctx, 100); !errors.Is(err, Busy) {
					t.Error("preparation before the answer", err)
				}
				if _, err := cancelOn(s, ctx, h, h.fixed.OperationID); !errors.Is(err, turn.Transition) || s.unknown {
					t.Error("unpublished turn moved", err)
				}
				return keep
			}
			if err := staged.Confirm(ctx, live); err != nil || asked != 1 || s.pending != nil || h.staged != nil {
				t.Fatal(err, asked)
			}
			if err := staged.Confirm(ctx, live); err != nil || asked != 1 {
				t.Fatal("known writes repeated", err, asked)
			}
			want := []*Conversation{earlier, staged}
			if !keep {
				want = want[:1]
				entry := j.writes[writes+1].Entry
				if j.count() != writes+2 || entry.Kind != "cancel" || !entry.Closed || entry.Before != j.writes[writes].Entry.After || entry.After.Result.Code != "NOT_DISPATCHED" || !h.closed {
					t.Fatalf("%+v", entry)
				}
				result, err := staged.Result(ctx)
				if err != nil || result.Outcome != string(turn.CancelledOutcome) || result.Code != "NOT_DISPATCHED" {
					t.Fatal(result, err)
				}
				if _, err := staged.Events(ctx, 0); err != nil {
					t.Fatal(err)
				}
			} else if j.count() != writes+1 {
				t.Fatal("writes", j.count()-writes)
			}
			for _, own := range want {
				prepared, err := prepareOn(s, ctx, 100)
				if err != nil || prepared.Lease.Identity.OperationID != own.handle.fixed.OperationID {
					t.Fatal(prepared, err)
				}
			}
			if _, err := prepareOn(s, ctx, 100); !errors.Is(err, turn.NotFound) {
				t.Fatal("an unexpected turn was queued", err)
			}
		})
	}
}

// recordingJournal keeps the context of each write.
type recordingJournal struct {
	*journalFixture
	contexts []context.Context
}

func (r *recordingJournal) Commit(ctx context.Context, w repo.JournalWrite) (*repo.JournalReceipt, error) {
	r.contexts = append(r.contexts, ctx)
	return r.journalFixture.Commit(ctx, w)
}

// A caller that leaves during the queueing write fences nothing: neither entry
// gets its deadline or its cancellation, and live is what sees it gone.
func TestReadIntentConfirmWritesOutliveTheirCaller(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	h := admit(t, s, "1")
	staged, err := stageConversation(context.Background(), s, h, input("1"), sendPermitted)
	if err != nil {
		t.Fatal(err)
	}
	recorded := &recordingJournal{journalFixture: j}
	s.deps.Journal = recorded
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	j.hook = func(repo.JournalWrite) { cancel() }
	if err := staged.Confirm(ctx, func() bool { return ctx.Err() == nil }); err != nil || s.unknown || len(recorded.contexts) != 2 {
		t.Fatal(err, s.unknown, len(recorded.contexts))
	}
	for _, written := range recorded.contexts {
		if _, bounded := written.Deadline(); bounded || written.Done() != nil || written.Err() != nil {
			t.Fatal("the caller reached a write")
		}
	}
	view, err := s.queue.Snapshot(identity(h.fixed))
	if err != nil || view.Phase != turn.Cancelled {
		t.Fatal(view, err)
	}
}
