package check

import (
	"context"
	"time"

	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	connectorcheck "github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
)

const (
	// receiptPoll is how often an armed check asks for its receipt: the owner
	// watches the check, so its answer shows as soon as it comes.
	receiptPoll = 500 * time.Millisecond
	// receiptWindow is how long ChatGPT has, from the arming, to call the tool.
	// Nothing extends it, so no check stays open for a caller that keeps asking.
	receiptWindow = 90 * time.Second
	// receiptLast bounds the last look, taken once the window has closed.
	receiptLast = 5 * time.Second
)

// settlements are the armed checks on their way to their end.
type settlements struct {
	// turn guards the rest. It is held over no call to anybody.
	turn chan struct{}
	// lifetime is what every settlement asks under; Close cancels it.
	lifetime context.Context
	cancel   context.CancelFunc
	closed   bool
	// open are the arms under way and the settlements they started.
	open map[*settlement]struct{}
	// newest is the last one started, whose attachment is still told.
	newest *settlement
}

// settlement ends one armed attempt: verified by its receipt, or unknown where
// none came in time.
type settlement struct {
	id   string
	done chan struct{}
	// started and attachment are guarded by the turn of settlements.
	started    bool
	attachment check.AttachmentRecord
}

func newSettlements() *settlements {
	lifetime, cancel := context.WithCancel(context.Background())
	return &settlements{turn: make(chan struct{}, 1), lifetime: lifetime, cancel: cancel, open: map[*settlement]struct{}{}}
}

// admit is false once the owner is closed.
func (s *settlements) admit(id string) (*settlement, bool) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if s.closed {
		return nil, false
	}
	next := &settlement{id: id, done: make(chan struct{})}
	s.open[next] = struct{}{}
	return next, true
}

// start makes the admitted one a settlement; false where a Close came between.
func (s *settlements) start(next *settlement) bool {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	if s.closed {
		return false
	}
	next.started, s.newest = true, next
	return true
}

func (s *settlements) finish(ended *settlement, attachment check.AttachmentRecord) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	ended.attachment = attachment
	delete(s.open, ended)
	close(ended.done)
}

// state says whether the check id is still being settled and, where not, what
// became of its attachment, if it was the last one started.
func (s *settlements) state(id string) (bool, check.AttachmentRecord) {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	for one := range s.open {
		if one.started && one.id == id {
			return true, ""
		}
	}
	if s.newest != nil && s.newest.id == id {
		return false, s.newest.attachment
	}
	return false, ""
}

// shut admits no more and cancels what is open; the channels close as each ends.
func (s *settlements) shut() []<-chan struct{} {
	s.turn <- struct{}{}
	defer func() { <-s.turn }()
	s.closed = true
	s.cancel()
	waiting := make([]<-chan struct{}, 0, len(s.open))
	for one := range s.open {
		waiting = append(waiting, one.done)
	}
	return waiting
}

// Close starts no further settlement, cancels those that wait for a receipt and
// waits for every one. A cancelled one publishes nothing: the next claim settles
// its attempt, as after a crash. One that has its receipt records it first.
func (o *Owner) Close(ctx context.Context) error {
	if o == nil || o.settlements == nil {
		return nil
	}
	for _, done := range o.settlements.shut() {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// await settles the armed check in the background. The hold is the settlement's
// from here on and ends with it; ended closes where somebody else ended it.
func (o *Owner) await(next *settlement, scope connectorcheck.Scope, ended <-chan struct{}) {
	window, stopWindow := o.holds.timers.Timer(receiptWindow)
	ticks, stopTicks := o.holds.timers.Ticker(receiptPoll)
	go func() {
		defer stopWindow()
		defer stopTicks()
		attachment := o.receipt(next.id, scope, ticks, window, ended)
		o.checked.drop(next.id)
		// The hold ends first: a settlement told as ended holds nothing.
		o.holds.end(next.id)
		o.settlements.finish(next, attachment)
	}()
}

// receipt waits for the receipt of the check id and publishes the one phase that
// ends it. Each publication is tried once. Whoever ends the hold settles the
// attempt himself, so nothing is published then, nor after a Close.
func (o *Owner) receipt(id string, scope connectorcheck.Scope, ticks, window <-chan time.Time, ended <-chan struct{}) check.AttachmentRecord {
	// The store takes a cancelled write as one of unknown outcome, so no Close
	// cancels a publication.
	kept := context.WithoutCancel(o.settlements.lifetime)
	for {
		seen := look{}
		select {
		case <-ended:
			return ""
		case <-o.settlements.lifetime.Done():
			return ""
		case <-ticks:
			seen = o.look(id, scope, window, ended)
		case <-window:
			seen.late = true
		}
		last := seen.late
		if last && seen.digest == "" && !seen.over {
			bound, stop := o.holds.timers.Timer(receiptLast)
			seen = o.look(id, scope, bound, ended)
			stop()
		}
		switch {
		case seen.over:
			return ""
		case seen.digest != "":
			receipt := check.Receipt{CheckID: scope.CheckID, Kind: string(scope.Mode), Digest: seen.digest}
			if _, _, err := o.store.AdvanceConnectionCheck(kept, id, check.Verified, &receipt); err != nil {
				return ""
			}
			// Only a confirmed durable terminal record releases this transient slot.
			// Failure to retire withholds a later check; it cannot erase this receipt.
			_ = o.native.RetireOriginalConnectionCheck(kept, id, scope)
			return o.record(kept, id)
		case last:
			_, _, _ = o.store.AdvanceConnectionCheck(kept, id, check.OutcomeUnknown, nil)
			return ""
		}
	}
}

// look is one question to the native owner for the receipt.
type look struct {
	// digest is the receipt's, empty where there is none or none could be read.
	digest string
	// late says that the time for it ran out before the answer, over that the
	// check or its owner ended.
	late, over bool
}

// look asks once. The native owner can be busy with a start for long, so the
// question is cancelled when its time runs out or the check ends.
func (o *Owner) look(id string, scope connectorcheck.Scope, until <-chan time.Time, ended <-chan struct{}) look {
	asking, cancel := context.WithCancel(o.settlements.lifetime)
	defer cancel()
	answer := make(chan string, 1)
	go func() {
		digest, err := o.native.ConfirmOriginalConnectionCheck(asking, id, scope)
		if err != nil {
			digest = ""
		}
		answer <- digest
	}()
	seen := look{}
	select {
	case seen.digest = <-answer:
	case <-until:
		seen.late = true
		cancel()
		seen.digest = <-answer
	case <-ended:
		cancel()
		<-answer
	}
	select {
	case <-ended:
		seen.over = true
	case <-o.settlements.lifetime.Done():
		seen.over = true
	default:
	}
	return seen
}
