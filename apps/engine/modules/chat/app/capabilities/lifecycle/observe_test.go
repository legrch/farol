package lifecycle

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestLateObservationCancellationCannotPublish(t *testing.T) {
	t.Run("original handle replaced", observationCannotPublishToAReplacementHandle)

	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	b.observeHook = func(browser.ObserveCommand) {
		if _, err := cancelOn(s, context.Background(), c.handle, c.handle.fixed.OperationID); err != domain.ErrLifecycleUnsettled {
			t.Fatalf("cancel=%v", err)
		}
	}
	if err := c.Observe(context.Background(), 100); err != domain.ErrLifecycleUnsettled {
		t.Fatal("late observation published")
	}
	if c.handle.output.UserID() != "" || c.handle.frames.Snapshot().LastSequence != 0 || len(b.sent) != 1 {
		t.Fatal("late observation reopened")
	}
}

func TestCancelledObservationLeavesAnotherWriterAndCursorAlone(t *testing.T) {
	s, c, b, j := sentConversation(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := newOtherWriter(t, s, j)
	b.observeHook = func(browser.ObserveCommand) {
		w.start()
		cancel()
	}
	err := c.Observe(ctx, 100)
	w.finish()
	if err != domain.ErrLifecycleCancelled || s.unknown || c.handle.sourceSequence != 0 || c.handle.output.UserID() != "" || c.handle.frames.Snapshot().LastSequence != 0 {
		t.Fatalf("Observe=%v unknown=%v cursor=%d", err, s.unknown, c.handle.sourceSequence)
	}
	b.observeHook = nil
	observeOK(t, c)
	if c.handle.sourceSequence != 1 || c.handle.output.UserID() == "" {
		t.Fatal("the cancelled read consumed the first event")
	}
}

func TestObservationMismatchNeverRebindsOrResends(t *testing.T) {
	for _, fault := range []string{"binding", "sequence", "user", "size", "error", "gap"} {
		t.Run(fault, func(t *testing.T) {
			s, b, _, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.events = observations("user-1", "reply-1", "pear")
			if err := c.Send(context.Background(), 100); err != nil {
				t.Fatal(err)
			}
			observeOK(t, c)
			b.observeFault = fault
			if err := c.Observe(context.Background(), 100); err != domain.ErrLifecycleUnsettled {
				t.Fatalf("Observe=%v", err)
			}
			if c.handle.output.Text() != "" || len(b.sent) != 1 {
				t.Fatal("mismatched observation published or resent")
			}
		})
	}
}

// otherWriter leaves the journal write of another turn's admission pending
// between start and finish.
type otherWriter struct {
	t       *testing.T
	s       *Capability
	entered chan struct{}
	release chan struct{}
	done    chan error
	started bool
}

func newOtherWriter(t *testing.T, s *Capability, j *journalFixture) *otherWriter {
	w := &otherWriter{
		t:       t,
		s:       s,
		entered: make(chan struct{}),
		release: make(chan struct{}),
		done:    make(chan error, 1),
	}
	j.hook = func(write repoport.JournalWrite) {
		if write.Entry.Binding.OperationID == route("other").OperationID {
			close(w.entered)
			<-w.release
		}
	}
	return w
}

func (w *otherWriter) start() {
	w.started = true
	go func() {
		_, err := admitOn(w.s, context.Background(), route("other"), intentDigest)
		w.done <- err
	}()
	<-w.entered
}

func (w *otherWriter) finish() {
	w.t.Helper()
	if !w.started {
		w.t.Fatal("the collision was never arranged")
	}
	close(w.release)
	if err := <-w.done; err != nil {
		w.t.Fatal("the other turn lost its write", err)
	}
}

func sentConversation(t *testing.T) (*Capability, *liveConversation, *conversationBrowser, *journalFixture) {
	t.Helper()
	s, b, j, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	return s, c, b, j
}

func observed(t *testing.T, c *liveConversation, j *journalFixture) ([]stream.Frame, []string) {
	t.Helper()
	frames, err := c.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, w := range j.writes {
		if w.Entry.Binding.OperationID == c.handle.fixed.OperationID {
			kinds = append(kinds, string(w.Entry.Kind))
		}
	}
	return frames, kinds
}

// The browser only read the event, so another turn's write is no uncertainty:
// the same event is asked for again and taken once, as if nothing had collided.
func TestObservationDuringAnotherWriteTakesTheEventOnce(t *testing.T) {
	t.Run("repeated completion", repeatedCompletionCannotRetainOrPublishTwice)

	_, plain, _, plainJournal := sentConversation(t)
	for range 4 {
		observeOK(t, plain)
	}
	wantFrames, wantKinds := observed(t, plain, plainJournal)
	// Where the other turn's write starts: during the browser read, between the
	// check of the answer and the write of the event, or after that write.
	for _, moment := range []string{"answered", "before-write", "after-write"} {
		for step, event := range []string{"accepted", "answer-delta", "completed", "quiescent"} {
			t.Run(moment+"/"+event, func(t *testing.T) {
				s, c, b, j := sentConversation(t)
				for range step {
					observeOK(t, c)
				}
				w := newOtherWriter(t, s, j)
				var asked []uint64
				written := j.count()
				gate := s.deps.Gate
				b.observeHook = func(r browser.ObserveCommand) {
					asked = append(asked, r.AfterSequence)
					switch moment {
					case "answered":
						w.start()
					case "before-write":
						s.deps.Gate = &onceGate{
							Gate: gate,
							once: w.start,
						}
					case "after-write":
						s.deps.Gate = &unlockGate{
							Gate: gate,
							released: func() {
								if !w.started && j.count() > written && s.pending == nil {
									w.start()
								}
							},
						}
					}
				}
				want, taken := domain.ErrLifecycleBusy, uint64(step)
				if moment == "after-write" {
					// The event is already written, so it is published.
					want, taken = "", taken+1
				}
				if err := c.Observe(context.Background(), 100); want == "" && err != nil || want != "" && !errors.Is(err, want) {
					t.Fatalf("Observe during another write = %v, want %q", err, want)
				}
				if s.unknown || c.handle.closed && step < 2 || c.handle.sourceSequence != taken {
					t.Fatal("a read collision changed the owner", s.unknown, c.handle.closed, c.handle.sourceSequence)
				}
				w.finish()
				s.deps.Gate = gate
				b.observeHook = func(r browser.ObserveCommand) { asked = append(asked, r.AfterSequence) }
				for range 4 - int(taken) {
					observeOK(t, c)
				}
				if moment != "after-write" && (len(asked) < 2 || asked[1] != asked[0]) {
					t.Fatal("the busy event was not asked for again", asked)
				}
				frames, kinds := observed(t, c, j)
				if !reflect.DeepEqual(frames, wantFrames) || !reflect.DeepEqual(kinds, wantKinds) {
					t.Fatal("the collision changed what was taken", kinds, wantKinds, len(frames), len(wantFrames))
				}
				if len(b.sent) != 1 {
					t.Fatal("collision sent again")
				}
			})
		}
	}
}

// The quiescent event writes twice. A release that finds the journal busy leaves
// the event to be read again, and that reading writes no second settlement.
func TestObservationRepeatsOnlyTheReleaseThatFoundTheJournalBusy(t *testing.T) {
	s, c, _, j := sentConversation(t)
	ctx := context.Background()
	for range 3 {
		observeOK(t, c)
	}
	result, err := c.Result(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	w := newOtherWriter(t, s, j)
	gate := s.deps.Gate
	s.deps.Gate = &unlockGate{
		Gate: gate,
		released: func() {
			if !w.started && s.pending == nil && j.writes[j.count()-1].Entry.Kind == "settle" {
				w.start()
			}
		},
	}
	if err := c.Observe(ctx, 100); !errors.Is(err, domain.ErrLifecycleBusy) {
		t.Fatalf("Observe with a busy release = %v", err)
	}
	if s.unknown || c.handle.sourceSequence != 3 || c.handle.releasedRevision != 0 {
		t.Fatal("busy release was not left for the next observation", s.unknown, c.handle.sourceSequence)
	}
	w.finish()
	s.deps.Gate = gate
	observeOK(t, c)
	_, kinds := observed(t, c, j)
	count := map[string]int{}
	for _, kind := range kinds {
		count[kind]++
	}
	if count["settle"] != 1 || count["release"] != 1 || c.handle.releasedRevision == 0 || c.handle.sourceSequence != 4 {
		t.Fatal("repeated observation did not finish the release", kinds, c.handle.sourceSequence)
	}
}

// A turn that moved while its event was read, on the same binding, takes nothing
// from that answer.
func TestObservationOfAMovedTurnIsBusyAndTakesNothing(t *testing.T) {
	s, c, b, j := sentConversation(t)
	b.observeHook = func(browser.ObserveCommand) {
		s.deps.Gate.Lock()
		defer s.deps.Gate.Unlock()
		view, err := s.queue.Snapshot(c.handle.fixed.Identity())
		if err != nil {
			t.Fatal(err)
		}
		moved := s.queue.Clone()
		if _, err := moved.AwaitOwner(view.Binding); err != nil {
			t.Fatal(err)
		}
		s.queue = moved
	}
	writes := j.count()
	if err := c.Observe(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleBusy) {
		t.Fatalf("Observe of a moved turn = %v", err)
	}
	if s.unknown || c.handle.sourceSequence != 0 || c.handle.output.UserID() != "" || j.count() != writes {
		t.Fatal("a moved turn took the answer")
	}
}

// A write of the observed event that was started and not confirmed stays
// unknown and closes the owner.
func TestUnconfirmedObservationWriteStaysUnknown(t *testing.T) {
	for step, event := range []string{"accepted", "answer-delta", "completed", "quiescent"} {
		t.Run(event, func(t *testing.T) {
			s, c, _, j := sentConversation(t)
			for range step {
				observeOK(t, c)
			}
			j.fault = "error"
			writes := j.count()
			if err := c.Observe(context.Background(), 100); err != domain.ErrLifecycleUnsettled {
				t.Fatalf("Observe with a lost write = %v", err)
			}
			if !s.unknown || c.handle.sourceSequence != uint64(step) || j.count() != writes+1 {
				t.Fatal("lost write became known", s.unknown, c.handle.sourceSequence)
			}
			j.fault = ""
			if _, err := admitOn(s, context.Background(), route("other"), intentDigest); err != domain.ErrLifecycleUnsettled {
				t.Fatalf("admission after a lost write = %v", err)
			}
		})
	}
}

// onceGate runs once after the owner first lets its gate go.
type onceGate struct {
	owner.Gate
	once func()
}

func (g *onceGate) Unlock() {
	hook := g.once
	g.once = nil
	g.Gate.Unlock()
	if hook != nil {
		hook()
	}
}

// A cut read keeps what is known. It is no fault, and another turn that still
// has to write its end is not held back by it.
func TestAPageThatIsGoneDuringAReadKeepsWhatIsKnown(t *testing.T) {
	s, c, b, j := sentConversation(t)
	observeOK(t, c)
	before, err := s.queue.Snapshot(c.handle.fixed.Identity())
	if err != nil {
		t.Fatal(err)
	}
	writes := j.count()
	b.gone = "observe"
	if err := c.Observe(context.Background(), 100); err != domain.ErrLifecycleUnsettled {
		t.Fatalf("Observe=%v", err)
	}
	after, err := s.queue.Snapshot(c.handle.fixed.Identity())
	if err != nil || after != before || j.count() != writes || len(b.sent) != 1 || s.unknown {
		t.Fatal(after, err, j.count()-writes, len(b.sent), s.unknown)
	}
	if _, err := admitOn(s, context.Background(), route("other"), intentDigest); err != nil {
		t.Fatal("another turn cannot write:", err)
	}
	if err := closes(s); err != nil {
		t.Fatal("the close has a fault:", err)
	}
}

func observationCannotPublishToAReplacementHandle(t *testing.T) {
	s, c, b, j := sentConversation(t)
	writes := j.count()
	b.observeHook = func(browser.ObserveCommand) {
		replacement := *c.handle
		s.handles[replacement.fixed.OperationID] = &replacement
	}
	if err := c.Observe(context.Background(), 100); err != domain.ErrLifecycleMismatch {
		t.Fatal(err)
	}
	if s.unknown || c.handle.sourceSequence != 0 || j.count() != writes {
		t.Fatal("stale read changed the owner")
	}
}

func repeatedCompletionCannotRetainOrPublishTwice(t *testing.T) {
	s, b, j, results := conversationOwner(t)
	c, _ := createPrepared(t, s)
	ctx := context.Background()
	events := observations("user-1", "reply-1", "pear")
	b.events = []browser.Observation{events[0], events[1], events[2], events[2], events[3]}
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		observeOK(t, c)
	}
	frames, kinds := observed(t, c, j)
	observeOK(t, c)
	again, written := observed(t, c, j)
	if !reflect.DeepEqual(frames, again) || !reflect.DeepEqual(kinds, written) || results.calls != 1 || len(b.sent) != 1 || c.handle.sourceSequence != 4 {
		t.Fatal("a repeated completion changed delivery or retention")
	}
	if err := c.acknowledge(ctx, c.handle.fixed.OperationID); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	if c.handle.releasedRevision == 0 {
		t.Fatal("the original turn was not released")
	}
}

func TestObserveAfterAwaitingOwner(t *testing.T) {
	events := observations("user-1", "reply-1", "pear")
	accepted, delta, completed := events[0], events[1], events[2]
	wait := browser.Observation{Kind: browser.AwaitingOwner}
	refused, unknown := completed, completed
	refused.Kind, unknown.Kind = browser.Refused, browser.OutcomeUnknown
	for _, tc := range []struct {
		name string
		page []browser.Observation
		want turn.Outcome
	}{
		{"delta", []browser.Observation{accepted, wait, delta, completed}, turn.Completed},
		{"accepted", []browser.Observation{wait, accepted, delta, completed}, turn.Completed},
		{"completed", []browser.Observation{accepted, delta, wait, completed}, turn.Completed},
		{"repeated wait", []browser.Observation{accepted, delta, wait, wait, completed}, turn.Completed},
		{"refused", []browser.Observation{accepted, delta, wait, refused}, turn.Refused},
		{"unknown", []browser.Observation{accepted, delta, wait, unknown}, turn.UnknownOutcome},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, c, b, j := sentConversation(t)
			b.events = tc.page
			waiting := false
			for i, event := range b.events {
				writes := j.count()
				observeOK(t, c)
				repeated := waiting && event.Kind == browser.AwaitingOwner
				if repeated {
					if j.count() != writes {
						t.Fatal("repeated wait wrote to the journal")
					}
				} else if j.count() != writes+1 {
					t.Fatalf("%s wrote %d entries", event.Kind, j.count()-writes)
				}
				waiting = event.Kind == browser.AwaitingOwner
				if s.unknown || c.handle.sourceSequence != uint64(i+1) || len(b.sent) != 1 {
					t.Fatal(event.Kind, s.unknown, c.handle.sourceSequence, len(b.sent))
				}
			}
			result, err := c.Result(context.Background())
			if err != nil || result.Outcome != string(tc.want) || result.Complete != (tc.want == turn.Completed) || result.Text != "pear" {
				t.Fatal(result, err)
			}
		})
	}
}

func TestInvalidObservationKeepsTurnWaiting(t *testing.T) {
	for _, fault := range []string{"stale", "sequence", "binding"} {
		t.Run(fault, func(t *testing.T) {
			s, c, b, j := sentConversation(t)
			b.events = []browser.Observation{b.events[0], {Kind: browser.AwaitingOwner}, b.events[1]}
			observeOK(t, c)
			observeOK(t, c)
			writes := j.count()
			b.observeFault = fault
			if err := c.Observe(context.Background(), 100); err != domain.ErrLifecycleUnsettled {
				t.Fatal(err)
			}
			view, err := s.queue.Snapshot(c.handle.fixed.Identity())
			if err != nil || view.Phase != turn.AwaitingOwner || c.handle.sourceSequence != 2 || j.count() != writes || len(b.sent) != 1 {
				t.Fatal(view, err, c.handle.sourceSequence, j.count()-writes, len(b.sent))
			}
		})
	}
}

func TestRefusalAfterDeltaRetainsIncompleteMessage(t *testing.T) {
	s, b, _, retained := conversationOwner(t)
	c, _ := createPrepared(t, s)
	ctx := context.Background()
	events := observations("user-1", "reply-1", "partial")
	events[2].Kind = browser.Refused
	b.events = events
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	observeOK(t, c)
	result, err := c.Result(ctx)
	if err != nil || result.Complete || result.Outcome != string(turn.Refused) || result.Text != "partial" || string(retained.payload) != "partial" {
		t.Fatalf("partial=%+v %v", result, err)
	}
	frames, err := c.Events(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	var event struct {
		Type     string `json:"type"`
		Response struct {
			Status string `json:"status"`
			Output []struct {
				Status string `json:"status"`
			} `json:"output"`
		} `json:"response"`
	}
	if json.Unmarshal(frames[len(frames)-1].Data, &event) != nil || event.Type != "response.failed" || event.Response.Status != "failed" || len(event.Response.Output) != 1 || event.Response.Output[0].Status != "incomplete" {
		t.Fatalf("failure event=%+v", event)
	}
	if len(b.sent) != 1 {
		t.Fatal("refusal resent")
	}
}

func frameLines(t *testing.T, c *liveConversation) string {
	t.Helper()
	frames, err := c.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	lines := make([]string, len(frames))
	for i, f := range frames {
		lines[i] = string(f.Data)
	}
	return strings.Join(lines, "~")
}

// The Responses frames sent for a completed answer and for a refusal, one per
// "~".
func TestResponseFrameGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind browser.ObservationKind
		want string
	}{
		{"FramesCompleted", browser.Completed, `{"response":{"id":"resp-operation-1","model":"chatgpt","object":"response","output":[],"status":"in_progress"},"sequence_number":1,"type":"response.created"}~{"item":{"content":[],"id":"reply-1","role":"assistant","status":"in_progress","type":"message"},"output_index":0,"sequence_number":2,"type":"response.output_item.added"}~{"content_index":0,"item_id":"reply-1","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"sequence_number":3,"type":"response.content_part.added"}~{"content_index":0,"delta":"a\u003cb\u003e\u0026c\u2028ж","item_id":"reply-1","output_index":0,"sequence_number":4,"type":"response.output_text.delta"}~{"content_index":0,"item_id":"reply-1","output_index":0,"sequence_number":5,"text":"a\u003cb\u003e\u0026c\u2028ж","type":"response.output_text.done"}~{"content_index":0,"item_id":"reply-1","output_index":0,"part":{"annotations":[],"text":"a\u003cb\u003e\u0026c\u2028ж","type":"output_text"},"sequence_number":6,"type":"response.content_part.done"}~{"item":{"content":[{"annotations":[],"text":"a\u003cb\u003e\u0026c\u2028ж","type":"output_text"}],"id":"reply-1","role":"assistant","status":"completed","type":"message"},"output_index":0,"sequence_number":7,"type":"response.output_item.done"}~{"response":{"id":"resp-operation-1","model":"chatgpt","object":"response","output":[{"content":[{"annotations":[],"text":"a\u003cb\u003e\u0026c\u2028ж","type":"output_text"}],"id":"reply-1","role":"assistant","status":"completed","type":"message"}],"status":"completed"},"sequence_number":8,"type":"response.completed"}`},
		{"FramesRefused", browser.Refused, `{"response":{"id":"resp-operation-1","model":"chatgpt","object":"response","output":[],"status":"in_progress"},"sequence_number":1,"type":"response.created"}~{"item":{"content":[],"id":"reply-1","role":"assistant","status":"in_progress","type":"message"},"output_index":0,"sequence_number":2,"type":"response.output_item.added"}~{"content_index":0,"item_id":"reply-1","output_index":0,"part":{"annotations":[],"text":"","type":"output_text"},"sequence_number":3,"type":"response.content_part.added"}~{"content_index":0,"delta":"a\u003cb\u003e\u0026c\u2028ж","item_id":"reply-1","output_index":0,"sequence_number":4,"type":"response.output_text.delta"}~{"response":{"error":{"code":"PROVIDER_REFUSED","message":"PROVIDER_REFUSED"},"id":"resp-operation-1","model":"chatgpt","object":"response","output":[{"content":[{"annotations":[],"text":"a\u003cb\u003e\u0026c\u2028ж","type":"output_text"}],"id":"reply-1","role":"assistant","status":"incomplete","type":"message"}],"status":"failed"},"sequence_number":5,"type":"response.failed"}`},
	} {
		s, b, _, _ := conversationOwner(t)
		c, _ := createPrepared(t, s)
		events := observations("user-1", "reply-1", "a<b>&c\u2028ж")
		events[2].Kind = tc.kind
		b.events = events
		if err := c.Send(context.Background(), 100); err != nil {
			t.Fatal(err)
		}
		observeOK(t, c)
		observeOK(t, c)
		observeOK(t, c)
		if got := frameLines(t, c); got != tc.want {
			t.Errorf("changed bytes: %s %s", tc.name, got)
		}
	}
}

// A consumer is served the committed delta while the next observation waits for
// its page: nothing of the end is there before it is written.
func TestUsefulModelConsumerDeltaBeforeBarrierReleasesTerminal(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "line two")
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	observeOK(t, c)
	entered, release := make(chan struct{}), make(chan struct{})
	b.observeHook = func(browser.ObserveCommand) {
		close(entered)
		<-release
	}
	var once sync.Once
	defer once.Do(func() { close(release) })
	done := make(chan error, 1)
	go func() { done <- c.Observe(ctx, 100) }()
	<-entered
	frames, err := c.Events(ctx, 0)
	if err != nil || len(frames) != 4 {
		t.Fatalf("consumer frames=%+v %v", frames, err)
	}
	if !strings.Contains(string(frames[3].Data), "response.output_text.delta") || !strings.Contains(string(frames[3].Data), "line two") {
		t.Fatalf("useful delta=%q", frames[3].Data)
	}
	for _, frame := range frames {
		if strings.Contains(string(frame.Data), "response.completed") {
			t.Fatal("terminal escaped barrier")
		}
	}
	if _, err := c.Result(ctx); err == nil {
		t.Fatal("future durable result invented")
	}
	once.Do(func() { close(release) })
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	result, err := c.Result(ctx)
	if err != nil || !result.Complete || result.Acknowledged || len(b.sent) != 1 {
		t.Fatalf("released result=%+v %v", result, err)
	}
}

// Of two observations that both saw an unreleased turn, the later one finds it
// over. That is no failure, and no page is asked.
func TestATurnThatIsOverHasNothingMoreToShow(t *testing.T) {
	s, c, b, _ := sentConversation(t)
	live, ctx := c, context.Background()
	for range 3 {
		observeOK(t, c)
	}
	result, err := live.Result(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := live.acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	observeOK(t, c)
	if c.handle.releasedRevision == 0 {
		t.Fatal("the turn was not released")
	}
	b.observeHook = func(browser.ObserveCommand) { t.Error("the page was asked") }
	if err := live.Observe(ctx, 100); err != nil || s.unknown {
		t.Fatal(err, s.unknown)
	}
}

func TestHomeProviderIdentityIsAdoptedOnlyAfterKnownAcceptedCommit(t *testing.T) {
	s, b, j, _ := conversationOwner(t)
	ctx := context.Background()
	c, binding := createPrepared(t, s)
	if binding.Document.ProviderState != turn.ProviderHome || binding.Document.ConversationID != "" || c.providerID != "" || len(s.providerOwners) != 0 {
		t.Fatal("pre-Send manufactured provider identity")
	}
	b.events = observations("first-user", "first-reply", "text")
	if err := c.Send(ctx, 100); err != nil {
		t.Fatal(err)
	}
	if c.providerID != "" || len(s.providerOwners) != 0 {
		t.Fatal("submitted became bound provider identity")
	}
	observeOK(t, c)
	if c.providerID != "fixture-conversation" || s.providerOwners[c.providerID] != c.handle.fixed {
		t.Fatal("accepted CID not owned")
	}
	var state capabilityport.CurrentTurn
	if err := c.handle.WithCurrent(ctx, func(v *capabilityport.CurrentTurn) error { state = *v; return nil }); err != nil {
		t.Fatal(err)
	}
	old := turn.Document{
		ProviderState:      turn.ProviderHome,
		ViewID:             binding.Document.ViewID,
		ViewGeneration:     binding.Document.ViewGeneration,
		DocumentGeneration: binding.Document.DocumentGeneration,
	}
	d := state.Turn.Binding.Document
	if d.ProviderState != turn.ProviderBound || d.ConversationID != c.providerID || d.ViewID != old.ViewID || d.ViewGeneration != old.ViewGeneration || d.DocumentGeneration != old.DocumentGeneration {
		t.Fatal("adoption changed physical scope")
	}
	if j.writes[len(j.writes)-1].Entry.Kind != "accept" || j.writes[len(j.writes)-1].Entry.Before.Binding.Document.ConversationID != "" || j.writes[len(j.writes)-1].Entry.After.Binding.Document.ConversationID != c.providerID {
		t.Fatal("CID adoption not journaled in accepted transition")
	}
	if result, err := c.Result(ctx); result != nil || err == nil {
		t.Fatal("acceptance fabricated terminal delivery")
	}
	for n := 0; n < 3; n++ {
		observeOK(t, c)
	}
	result, err := c.Result(ctx)
	if err != nil || !result.Complete {
		t.Fatal(err)
	}
	if _, err := followOn(s, ctx, c, followInput()); err == nil {
		t.Fatal("follow without real ACK")
	}
	if err := c.acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	next, err := followOn(s, ctx, c, followInput())
	if err != nil || next.target.Mode != conversation.OwnedSaved || next.target.ConversationID != c.providerID {
		t.Fatal("bound followup missing", err)
	}
	if len(b.sent) != 1 {
		t.Fatal("extra Send")
	}
}

func TestAcceptedIdentityFailuresCannotPublishProviderOwnership(t *testing.T) {
	for _, fault := range []string{"collision", "document", "journal", "missing-cid"} {
		t.Run(fault, func(t *testing.T) {
			s, b, j, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.events = observations("u", "r", "text")
			if err := c.Send(context.Background(), 100); err != nil {
				t.Fatal(err)
			}
			switch fault {
			case "collision":
				s.providerOwners["fixture-conversation"] = route("other")
			case "document":
				b.observeFault = "binding"
			case "journal":
				j.fault = "error"
			case "missing-cid":
				b.events[0].Kind = browser.AnswerDelta
				b.events[0].ReplyID = "r"
				b.events[0].SegmentID = "s"
				b.events[0].Text = "text"
			}
			if err := c.Observe(context.Background(), 100); !errors.Is(err, domain.ErrLifecycleUnsettled) {
				t.Fatal("false accepted result", err)
			}
			if c.providerID != "" || s.providerOwners["fixture-conversation"] == c.handle.fixed {
				t.Fatal("failure published ownership")
			}
			if err := c.Send(context.Background(), 100); err == nil || len(b.sent) != 1 {
				t.Fatal("failure retried Send")
			}
		})
	}
}

func TestUnknownRequiredControlsAndPinnedEchoCannotDispatch(t *testing.T) {
	cases := map[string]func(*browser.SendVerification){
		"echo-only":         func(v *browser.SendVerification) { v.Observed = selection.Facts{} },
		"model-unknown":     func(v *browser.SendVerification) { v.Observed.Model = selection.ControlFact{} },
		"effort-unknown":    func(v *browser.SendVerification) { v.Observed.Effort = selection.ControlFact{} },
		"connector-unknown": func(v *browser.SendVerification) { v.Observed.Connector = selection.ControlFact{} },
		"policy-change":     func(v *browser.SendVerification) { v.Required.Effort = false },
		"configured-source": func(v *browser.SendVerification) { v.Observed.Model.Source = "configured" },
		"missing-literal":   func(v *browser.SendVerification) { v.Observed.Model.Literal = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			s, b, _, _ := conversationOwner(t)
			c, _ := createPrepared(t, s)
			b.verifyHook = mutate
			if err := c.Send(context.Background(), 100); err == nil || len(b.sent) != 0 {
				t.Fatal("unproven selector dispatched", err)
			}
		})
	}
}

func TestDeclaredCapabilityKeepsUnavailableEffortUnknownAndPolicyImmutable(t *testing.T) {
	// This fixture selects a route whose declared capability has no effort control.
	// Required flags are fixed BEFORE admission, never lowered to rescue a failed proof.
	s, b, _, _ := conversationOwner(t)
	ctx := context.Background()
	i := input("1")
	i.Required.Effort = false
	c, err := createOn(s, ctx, i)
	if err != nil {
		t.Fatal(err)
	}
	changed := i
	changed.Required.Effort = true
	if _, err := createOn(s, ctx, changed); err != domain.ErrTurnConflict {
		t.Fatal("queued capability policy replaced", err)
	}
	if _, err := prepareOn(s, ctx, 100); err != nil {
		t.Fatal(err)
	}
	b.verifyHook = func(v *browser.SendVerification) { v.Observed.Effort = selection.ControlFact{} }
	if err := c.Send(ctx, 100); err != nil || len(b.sent) != 1 {
		t.Fatal("declared capability refused", err)
	}
	if err := c.WithConversation(ctx, func(v conversation.State) error {
		if v.Evidence.Observed.Effort.Source != selection.FactUnknown || v.Evidence.Observed.Effort.Value != "" || v.Evidence.Requested.Effort != "low" || v.Evidence.PinnedSource != "configured-pinned-scope" {
			t.Fatal("configured effort became observed")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}
