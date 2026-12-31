package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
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
	if _, err := s.queue.Clone().Admit(i.Binding.Identity(), intentDigest); err != nil {
		t.Fatal("original queue admission was rewritten", err)
	}
	if _, err := s.queue.Clone().Admit(i.Binding.Identity(), canonical); !errors.Is(err, turn.Conflict) {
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
	if err != nil || prepared.Lease.Identity != browser.LeaseOf(turn.Reservation{Identity: i.Binding.Identity()}).Identity {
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
	if b.sent[0].IntentDigest != canonical || b.sent[0].Prompt != i.Prompt || b.sent[0].Binding.Lease.Identity != browser.LeaseOf(turn.Reservation{Identity: i.Binding.Identity()}).Identity {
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
		apply func(*conversation.Input)
	}{
		{"prompt", func(i *conversation.Input) { i.Prompt += " changed" }},
		{"selection", func(i *conversation.Input) { i.Selection.ModelID = "other" }},
		{"required", func(i *conversation.Input) { i.Required.Effort = false }},
		{"resolution", func(i *conversation.Input) {
			i.Resolution = selection.ModelResolution{RequestedAlias: "chatgpt", RequestedExecutor: "farol", Resolved: i.Selection, ConfigSHA256: strings.Repeat("b", 64), TranslationID: "configured"}
		}},
		{"binding", func(i *conversation.Input) { i.Binding.ParticipantID = "other" }},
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
		apply func(*Service, *conversation.Input)
	}{
		{"empty prompt", func(_ *Service, i *conversation.Input) { i.Prompt = "" }},
		{"large prompt", func(_ *Service, i *conversation.Input) { i.Prompt = strings.Repeat("x", promptBytesLimit+1) }},
		{"invalid UTF8", func(_ *Service, i *conversation.Input) { i.Prompt = string([]byte{0xff}) }},
		{"selection", func(_ *Service, i *conversation.Input) { i.Selection.Provider = "other" }},
		{"required", func(_ *Service, i *conversation.Input) { i.Required.Mode = true }},
		{"resolution", func(_ *Service, i *conversation.Input) { i.Resolution.TranslationID = "incomplete" }},
		{"digester", func(s *Service, _ *conversation.Input) { s.deps.IntentDigests = nil }},
		{"browser", func(s *Service, _ *conversation.Input) { s.deps.Browser = nil }},
		{"retention budget", func(s *Service, _ *conversation.Input) { s.deps.ResultBytesLimit = OutputBytesLimit - 1 }},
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
	for _, state := range []string{"foreign", "stale", "cancelled", "queued", "reserved", "sent", "result", "frozen"} {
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
				applyOK(t, s, h, enqueue())
			case "reserved":
				prepared(t, s, h)
			case "sent":
				running(t, s, h)
			case "result":
				binding := running(t, s, h)
				if _, err := finishOn(s, context.Background(), h, binding, turn.Result{ID: "completed-read", Outcome: turn.Completed, Code: "COMPLETED"}, []byte("read result")); err != nil {
					t.Fatal(err)
				}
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
	for _, fault := range []string{"error", "nil", "revision", "scope", "entry"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			h := admit(t, s, "1")
			j.fault = fault
			if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || err == nil {
				t.Fatal(c, err)
			}
			if h.conversation != nil || h.prompt != "" || h.frames != nil || h.digest != intentDigest {
				t.Fatal("unknown published conversation")
			}
			expectUnavailable(t, h)
			writes := j.count()
			j.fault = ""
			if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, domainlifecycle.Unsettled) || j.count() != writes {
				t.Fatal("unknown promotion retried", c, err)
			}
			if err := withdrawOn(s, context.Background(), h); !errors.Is(err, domainlifecycle.Unsettled) || j.count() != writes || len(b.prepares)+len(b.sent) != 0 {
				t.Fatal("unknown withdrawn", err)
			}
		})
	}
}

func TestReadIntentPendingPromotionRefusesOtherMoves(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	h := admit(t, s, "1")
	entered, release := make(chan struct{}), make(chan struct{})
	j.hook = func(repo.JournalWrite) { close(entered); <-release }
	done := make(chan error, 1)
	go func() { _, err := promoteOn(s, context.Background(), h, input("1")); done <- err }()
	<-entered
	if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, domainlifecycle.Busy) {
		t.Fatal("pending promotion replay", err)
	}
	if err := withdrawOn(s, context.Background(), h); !errors.Is(err, domainlifecycle.Busy) {
		t.Fatal("pending withdrawal", err)
	}
	if _, err := cancelOn(s, context.Background(), h, "cancel"); !errors.Is(err, turn.Transition) {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil || h.conversation == nil || h.closed || j.count() != 2 {
		t.Fatal("pending promotion was lost", err)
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
		if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, domainlifecycle.Invalid) || j.count() != 1 || h.conversation != nil {
			t.Fatal("broken digest admitted", c, err)
		}
	}
}

func TestReadIntentPromotionAcceptsExactUTF8PromptByteLimit(t *testing.T) {
	s, _, j, _ := conversationOwner(t)
	h, i := admit(t, s, "1"), input("1")
	i.Prompt = strings.Repeat("é", promptBytesLimit/2)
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
	c, err := createAuthorized(s, context.Background(), i, sendPermitted)
	if !errors.Is(err, turn.Conflict) || c != nil || promotionErr != nil || promoted == nil || j.count() != 2 {
		t.Fatal("Create read promotion fields after releasing Gate", c, err, promotionErr)
	}
	if duplicate, err := createAuthorized(s, context.Background(), i, sendPermitted); err != nil || duplicate != promoted || j.count() != 2 {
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
	if promotionErr != nil || prepareErr != nil || !errors.Is(err, domainlifecycle.Mismatch) || view != nil || len(b.sent) != 0 || len(b.verifies) != 0 || j.count() != 4 {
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
		go func() {
			defer wg.Done()
			<-start
			created, createErr = createAuthorized(s, context.Background(), i, sendPermitted)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, sendErr = sendOn(s, context.Background(), h, "crossed prompt", 100, "failure")
		}()
		close(start)
		wg.Wait()
		if promotionErr != nil || promoted == nil || (createErr == nil && created != promoted) || (createErr != nil && !errors.Is(createErr, domainlifecycle.Busy) && !errors.Is(createErr, turn.Conflict)) || sendErr == nil || len(b.sent) != 0 || j.count() != 2 {
			t.Fatal("concurrent promotion lost coherent owner", promotionErr, createErr, sendErr)
		}
	}
}
