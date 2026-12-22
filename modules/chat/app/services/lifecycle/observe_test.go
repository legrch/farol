package lifecycle

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/app/ports/repo"
	"github.com/legrch/farol/modules/chat/domain/browser"
	"github.com/legrch/farol/modules/chat/domain/stream"
)

func TestLateObservationCancellationCannotPublish(t *testing.T) {
	s, b, _, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	b.observeHook = func(browser.ObserveRequest) {
		if err := c.Cancel(context.Background()); err != Unsettled {
			t.Fatalf("cancel=%v", err)
		}
	}
	if err := c.Observe(context.Background(), 100); err != Unsettled {
		t.Fatal("late observation published")
	}
	if c.handle.output.Accepted || c.handle.frames.Snapshot().LastSequence != 0 || len(b.sent) != 1 {
		t.Fatal("late observation reopened")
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
			if err := c.Observe(context.Background(), 100); err != Unsettled {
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
	s       *Service
	entered chan struct{}
	release chan struct{}
	done    chan error
	write   func() error
	started bool
}

func newOtherWriter(t *testing.T, s *Service, j *journalFixture) *otherWriter {
	w := &otherWriter{t: t, s: s, entered: make(chan struct{}), release: make(chan struct{}), done: make(chan error, 1)}
	w.write = func() error {
		_, err := admitOn(s, context.Background(), route("other"), intentDigest)
		return err
	}
	var once sync.Once
	j.hook = func(write repo.JournalWrite) {
		if write.Entry.Binding.OperationID == route("other").OperationID {
			once.Do(func() {
				close(w.entered)
				<-w.release
			})
		}
	}
	return w
}

// newWithdrawingWriter holds the withdrawal of a preview at its first write; it
// keeps the writer through its second.
func newWithdrawingWriter(t *testing.T, s *Service, j *journalFixture) *otherWriter {
	preview := admit(t, s, "other")
	w := newOtherWriter(t, s, j)
	w.write = func() error { return withdrawOn(s, context.Background(), preview) }
	return w
}

func (w *otherWriter) start() {
	w.started = true
	go func() { w.done <- w.write() }()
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

func sentConversation(t *testing.T) (*Service, *Conversation, *conversationBrowser, *journalFixture) {
	t.Helper()
	s, b, j, _ := conversationOwner(t)
	c, _ := createPrepared(t, s)
	b.events = observations("user-1", "reply-1", "pear")
	if err := c.Send(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	return s, c, b, j
}

func observed(t *testing.T, c *Conversation, j *journalFixture) ([]stream.Frame, []string) {
	t.Helper()
	frames, err := c.Events(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, w := range j.writes {
		if w.Entry.Binding.OperationID == c.handle.fixed.OperationID {
			kinds = append(kinds, w.Entry.Kind)
		}
	}
	return frames, kinds
}

// The browser only read the event, so another turn's write is no uncertainty:
// the same event is asked for again and taken once, as if nothing had collided.
// The admission and withdrawal of a read intent are such writes, and the reply
// that carries the event is read while their desktop calls write.
func TestObservationDuringAnotherWriteTakesTheEventOnce(t *testing.T) {
	_, plain, _, plainJournal := sentConversation(t)
	for range 4 {
		observeOK(t, plain)
	}
	wantFrames, wantKinds := observed(t, plain, plainJournal)
	// Where the other turn's write starts: during the browser read, between the
	// check of the answer and the write of the event, or after that write.
	writers := map[string]func(*testing.T, *Service, *journalFixture) *otherWriter{"admission": newOtherWriter, "withdrawal": newWithdrawingWriter}
	for _, moment := range []string{"answered", "before-write", "after-write"} {
		for step, event := range []string{"accepted", "answer-delta", "completed", "quiescent"} {
			for writer, newWriter := range writers {
				t.Run(writer+"/"+moment+"/"+event, func(t *testing.T) {
					s, c, b, j := sentConversation(t)
					for range step {
						observeOK(t, c)
					}
					w := newWriter(t, s, j)
					var asked []uint64
					written := j.count()
					gate := s.deps.Gate
					b.observeHook = func(r browser.ObserveRequest) {
						asked = append(asked, r.AfterSequence)
						switch moment {
						case "answered":
							w.start()
						case "before-write":
							s.deps.Gate = &callerUnlockGate{Gate: gate, once: w.start}
						case "after-write":
							s.deps.Gate = &unlockGate{Gate: gate, released: func() {
								if !w.started && j.count() > written && s.pending == nil {
									w.start()
								}
							}}
						}
					}
					want, taken := Busy, uint64(step)
					if moment == "after-write" {
						// The event is already written, so it is published.
						want, taken = "", taken+1
					}
					if err := c.Observe(context.Background(), 100); want == "" && err != nil || want != "" && err != want {
						t.Fatalf("Observe during another write = %v, want %q", err, want)
					}
					if s.unknown || c.handle.closed && step < 2 || c.handle.sourceSequence != taken {
						t.Fatal("a read collision changed the owner", s.unknown, c.handle.closed, c.handle.sourceSequence)
					}
					w.finish()
					s.deps.Gate = gate
					b.observeHook = func(r browser.ObserveRequest) { asked = append(asked, r.AfterSequence) }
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
}

// The other events that write: a failure of the provider and a wait for the
// owner are served again too.
func TestObservationOfAFailureOrAWaitDuringAnotherWriteIsBusy(t *testing.T) {
	for _, kind := range []browser.ObservationKind{browser.Refused, browser.OutcomeUnknown, browser.AwaitingOwner} {
		t.Run(string(kind), func(t *testing.T) {
			s, c, b, j := sentConversation(t)
			b.events = []browser.Observation{{Kind: kind}}
			w := newOtherWriter(t, s, j)
			b.observeHook = func(browser.ObserveRequest) { w.start() }
			if err := c.Observe(context.Background(), 100); err != Busy {
				t.Fatalf("Observe during another write = %v", err)
			}
			if s.unknown || c.handle.sourceSequence != 0 {
				t.Fatal("a read collision changed the owner", s.unknown, c.handle.sourceSequence)
			}
			w.finish()
			b.observeHook = nil
			observeOK(t, c)
			if s.unknown || c.handle.sourceSequence == 0 {
				t.Fatal("the event was not taken", s.unknown, c.handle.sourceSequence)
			}
		})
	}
}

// A Prepare or Send holds the writer until its reply is settled, so a preview's
// admission or withdrawal cannot be writing when that reply is read.
func TestReadIntentWritesWaitForAPrepareOrSend(t *testing.T) {
	s, j, b := retiringOwner(t)
	ctx := context.Background()
	preview := admit(t, s, "preview")
	h := admit(t, s, "1")
	calls := 0
	refused := func() {
		calls++
		before := j.count()
		if _, err := admitOn(s, ctx, route("2"), intentDigest); err != Busy {
			t.Fatal("admission during a browser call", err)
		}
		if err := withdrawOn(s, ctx, preview); err != Busy {
			t.Fatal("withdrawal during a browser call", err)
		}
		if s.unknown || preview.closed || j.count() != before {
			t.Fatal("a refused preview write changed the owner", s.unknown, preview.closed)
		}
	}
	b.prepareHook = func(client.PrepareRequest) { refused() }
	b.sendHook = func(client.SendRequest) { refused() }
	// The preview is not queued, so the turn is the one prepared.
	prepared(t, s, h)
	if _, err := sendOn(s, ctx, h, "fixture prompt", 1000, "result"); err != nil || calls != 2 || s.unknown {
		t.Fatal("the browser replies were not settled", err, calls)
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
	if err := c.Acknowledge(ctx, result.ResultID); err != nil {
		t.Fatal(err)
	}
	w := newOtherWriter(t, s, j)
	gate := s.deps.Gate
	s.deps.Gate = &unlockGate{Gate: gate, released: func() {
		if !w.started && s.pending == nil && j.writes[j.count()-1].Entry.Kind == string(Settle) {
			w.start()
		}
	}}
	if err := c.Observe(ctx, 100); err != Busy {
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
	if count[string(Settle)] != 1 || count[string(Release)] != 1 || c.handle.releasedRevision == 0 || c.handle.sourceSequence != 4 {
		t.Fatal("repeated observation did not finish the release", kinds, c.handle.sourceSequence)
	}
}

// A turn that moved while its event was read, on the same binding, takes nothing
// from that answer.
func TestObservationOfAMovedTurnIsBusyAndTakesNothing(t *testing.T) {
	s, c, b, j := sentConversation(t)
	b.observeHook = func(browser.ObserveRequest) {
		s.deps.Gate.Lock()
		defer s.deps.Gate.Unlock()
		view, err := s.queue.Snapshot(identity(c.handle.fixed))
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
	if err := c.Observe(context.Background(), 100); err != Busy {
		t.Fatalf("Observe of a moved turn = %v", err)
	}
	if s.unknown || c.handle.sourceSequence != 0 || c.handle.output.Accepted || j.count() != writes {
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
			if err := c.Observe(context.Background(), 100); err != Unsettled {
				t.Fatalf("Observe with a lost write = %v", err)
			}
			if !s.unknown || c.handle.sourceSequence != uint64(step) || j.count() != writes+1 {
				t.Fatal("lost write became known", s.unknown, c.handle.sourceSequence)
			}
			j.fault = ""
			if _, err := admitOn(s, context.Background(), route("other"), intentDigest); err != Unsettled {
				t.Fatalf("admission after a lost write = %v", err)
			}
		})
	}
}
