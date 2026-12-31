package lifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

func TestReadIntentWithdrawalKnownCancelAckAndDuplicate(t *testing.T) {
	s, b, j, retained := conversationOwner(t)
	h := admit(t, s, "1")
	if err := freezeOn(s, context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := withdrawOn(s, context.Background(), h); err != nil {
		t.Fatal(err)
	}
	view, err := s.queue.Snapshot(h.fixed.Identity())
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
				applyOK(t, s, h, enqueue())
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
					if string(w.Entry.Kind) == kind {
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
				if err := withdrawOn(s, context.Background(), h); !errors.Is(err, domainlifecycle.Unsettled) || j.count() != writes {
					t.Fatal("unknown withdrawal retried", err)
				}
				if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, domainlifecycle.Unsettled) || j.count() != writes {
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
				if string(w.Entry.Kind) == kind {
					close(entered)
					<-release
				}
			}
			done := make(chan error, 1)
			go func() { done <- withdrawOn(s, context.Background(), h) }()
			<-entered
			expectUnavailable(t, h)
			writes := j.count()
			if err := withdrawOn(s, context.Background(), h); !errors.Is(err, domainlifecycle.Busy) || j.count() != writes {
				t.Fatal("pending withdrawal replayed", err)
			}
			if c, err := promoteOn(s, context.Background(), h, input("1")); c != nil || !errors.Is(err, domainlifecycle.Busy) || j.count() != writes {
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
	if err != nil || !interleaved || stoleWriter || !errors.Is(prepareErr, domainlifecycle.Busy) {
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
