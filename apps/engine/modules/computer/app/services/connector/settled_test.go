package connector_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// armedPing is an armed check whose settlement the test drives.
type armedPing struct {
	pinging
	tick, window chan time.Time
	// recording closes when the attachment is being recorded, which then lasts
	// until release closes.
	recording, release chan struct{}
}

func armedOne(t *testing.T) armedPing {
	t.Helper()
	owner, store, native, slot, ready := judging(t)
	native.binding.ProofCurrent, native.binding.ProofDigest, native.binding.ProofWorkspaceID = true, checkDigest, "work"
	attachments := &attachDouble{store: store, answer: check.AttachmentRecorded}
	owner.Judges(connector.CheckReadiness{Records: ready, Process: ready, Claims: ready, Recovered: ready,
		Attachments: attachments, BuildID: "build"})
	taken(t, owner, claiming, preparing, arming)
	tick, window := slot.timers.settlement(t)
	return armedPing{pinging: pinging{owner, store, native, slot, ready, attachments}, tick: tick, window: window}
}

// slowly makes the record of the attachment last until release.
func (p *armedPing) slowly() {
	recording, release := make(chan struct{}), make(chan struct{})
	p.recording, p.release = recording, release
	p.attachments.during = func() { close(recording); <-release }
}

// fired fires one timer of the settlement and waits until it ended.
func (p armedPing) fired(t *testing.T, timer chan time.Time) connector.Observation {
	t.Helper()
	timer <- time.Time{}
	return settled(t, p.owner, checkID)
}

// published are the phases asked of the store since the arm's intent.
func (p armedPing) published(t *testing.T, want ...check.Phase) {
	t.Helper()
	if got := p.store.publications(); !slices.Equal(got, append([]check.Phase{check.DispatchIntent}, want...)) {
		t.Fatal(got)
	}
}

func (p armedPing) observed(t *testing.T) connector.Observation {
	t.Helper()
	seen, err := p.owner.Observe(ctx, checkID)
	if err != nil {
		t.Fatal(err)
	}
	return seen
}

func TestAReceiptAtATickVerifiesOnce(t *testing.T) {
	p := armedOne(t)
	// Ticks without a receipt, or that could not ask, publish nothing.
	looked := make(chan struct{})
	p.native.confirming = func(context.Context) { looked <- struct{}{} }
	digest := p.native.digest
	p.native.digest = ""
	p.tick <- time.Time{}
	<-looked
	p.native.digest, p.native.confirmErr = digest, errors.New("slot busy")
	p.tick <- time.Time{}
	<-looked
	p.native.confirming, p.native.confirmErr = nil, nil
	p.slowly()
	p.tick <- time.Time{}
	<-p.recording
	if seen := p.observed(t); !seen.Settling || seen.Attachment != "" || seen.Entry.Phase != check.Verified || p.slot.count() != 1 {
		t.Fatal("while it records", seen, p.slot.count())
	}
	// A Send record that comes now is refused and takes nothing from it.
	if _, err := p.owner.RecordSend(ctx, checkID); err == nil || p.slot.count() != 1 || p.store.entry().Phase != check.Verified {
		t.Fatal("a late send", err, p.slot.count(), p.store.entry().Phase)
	}
	close(p.release)
	seen := settled(t, p.owner, checkID)
	if seen.Attachment != check.AttachmentRecorded || seen.Entry.Receipt.Digest != digest || p.slot.count() != 0 ||
		p.native.asks != 3 || p.native.retired != 1 || len(p.attachments.scopes) != 1 {
		t.Fatal(seen, p.slot.count(), p.native.retired)
	}
	p.published(t, check.Verified, check.SendAcknowledged)
}

// Nobody asks anything after the arm, and the check still ends.
func TestAnArmedCheckEndsWithoutAnybodyAsking(t *testing.T) {
	for name, row := range map[string]struct {
		digest string
		err    error
		phase  check.Phase
	}{
		"with a receipt":      {digest: checkDigest, phase: check.Verified},
		"without one":         {phase: check.OutcomeUnknown},
		"when it cannot look": {digest: checkDigest, err: errors.New("slot lost"), phase: check.OutcomeUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			p := armedOne(t)
			p.native.digest, p.native.confirmErr = row.digest, row.err
			timer := p.window
			if row.phase == check.Verified {
				timer = p.tick
			}
			timer <- time.Time{}
			eventually(t, "still held", func() bool { return p.slot.count() == 0 })
			if p.store.entry().Phase != row.phase || p.native.asks != 1 {
				t.Fatal(p.store.entry().Phase, p.native.asks)
			}
			p.published(t, row.phase)
		})
	}
}

// The last look wins over the window that closes.
func TestAReceiptAtTheCloseOfTheWindowWins(t *testing.T) {
	p := armedOne(t)
	if seen := p.fired(t, p.window); seen.Entry.Phase != check.Verified || seen.Attachment != check.AttachmentRecorded {
		t.Fatal(seen)
	}
	p.published(t, check.Verified)
}

// Neither a Send record nor an observation extends the window, and a Send record
// after the end changes nothing.
func TestTheWindowRunsFromTheArming(t *testing.T) {
	p := armedOne(t)
	p.native.digest = ""
	taken(t, p.owner, sent, observing)
	if len(p.slot.timers.windows) != 0 {
		t.Fatal("another window")
	}
	if seen := p.fired(t, p.window); seen.Entry.Phase != check.OutcomeUnknown || p.slot.count() != 0 {
		t.Fatal(seen, p.slot.count())
	}
	if _, err := p.owner.RecordSend(ctx, checkID); err == nil || p.store.entry().Phase != check.OutcomeUnknown {
		t.Fatal(err, p.store.entry().Phase)
	}
}

// The arm's caller takes nothing with him when he leaves.
func TestASettlementOutlivesTheCallThatArmed(t *testing.T) {
	owner, store, _, slot, _ := holding(t)
	taken(t, owner, claiming, preparing)
	caller, leave := context.WithCancel(context.Background())
	if _, err := owner.Arm(caller, checkID); err != nil {
		t.Fatal(err)
	}
	leave()
	taken(t, owner, receipt(t, slot))
	if store.entry().Phase != check.Verified {
		t.Fatal(store.entry().Phase)
	}
}

func TestAFailedPublicationIsNotFollowedByAnother(t *testing.T) {
	p := armedOne(t)
	p.store.verify = errors.New("receipt ACK lost")
	// The window's own look: no unknown follows a verified that failed.
	if seen := p.fired(t, p.window); seen.Entry.Phase != check.DispatchIntent || seen.Attachment != "" {
		t.Fatal(seen)
	}
	p.published(t, check.Verified)
	if p.slot.count() != 0 || p.native.retired != 0 || len(p.attachments.scopes) != 0 {
		t.Fatal(p.slot.count(), p.native.retired)
	}
}

func TestAStopBeforeTheReceiptLeavesTheSettlementNothingToPublish(t *testing.T) {
	for name, stop := range map[string]func(armedPing){
		"between ticks": func(p armedPing) { p.slot.end() },
		"while it looks": func(p armedPing) {
			p.native.confirming = func(context.Context) { p.slot.end() }
			p.tick <- time.Time{}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := armedOne(t)
			stop(p)
			seen := settled(t, p.owner, checkID)
			if seen.Entry.Phase != check.OutcomeUnknown || seen.Attachment != "" || len(p.attachments.scopes) != 0 {
				t.Fatal(seen)
			}
			// The Stop's own two: what was never armed, then unknown.
			p.published(t, check.RefusedBeforeSend, check.OutcomeUnknown)
		})
	}
}

// A native owner that is busy keeps neither a stopped check nor one whose time
// ran out: the look is cancelled, and nothing else has to end it.
func TestALookThatIsNotAnsweredIsCancelled(t *testing.T) {
	for name, row := range map[string]struct {
		stop      bool
		looks     int
		published []check.Phase
	}{
		"by a Stop":     {stop: true, looks: 1, published: []check.Phase{check.RefusedBeforeSend, check.OutcomeUnknown}},
		"by its window": {looks: 2, published: []check.Phase{check.OutcomeUnknown}},
	} {
		t.Run(name, func(t *testing.T) {
			p := armedOne(t)
			p.native.confirmErr = context.Canceled
			looking := make(chan struct{}, 2)
			p.native.confirming = func(asking context.Context) { looking <- struct{}{}; <-asking.Done() }
			p.tick <- time.Time{}
			<-looking
			if row.stop {
				p.slot.end()
			} else {
				p.window <- time.Time{}
				<-looking
				last := <-p.slot.timers.lasts
				last <- time.Time{}
			}
			seen := settled(t, p.owner, checkID)
			if seen.Entry.Phase != check.OutcomeUnknown || p.slot.count() != 0 || p.native.asks != row.looks {
				t.Fatal(seen, p.slot.count(), p.native.asks)
			}
			p.published(t, row.published...)
		})
	}
}

func TestANewerClaimEndsTheEarlierSettlement(t *testing.T) {
	p := armedOne(t)
	if _, first, err := p.owner.Claim(ctx, checkCall, checkDigest); err != nil || !first {
		t.Fatal(first, err)
	}
	if seen := settled(t, p.owner, checkID); seen.Entry.Phase != check.OutcomeUnknown || seen.Attachment != "" {
		t.Fatal(seen)
	}
	p.published(t)
	if p.slot.count() != 1 || p.native.asks != 0 {
		t.Fatal("the newer check's hold", p.slot.count(), p.native.asks)
	}
}

// A receipt verified between the record of a Send and the slot's refusal of it
// keeps the hold with its settlement.
func TestAnUnrecordedSendOfAVerifiedCheckKeepsItsHold(t *testing.T) {
	p := armedOne(t)
	p.slowly()
	p.native.sendErr = errors.New("check retired")
	sending := func() {
		p.tick <- time.Time{}
		<-p.recording
	}
	// The Send counted, whether its caller still waits or not.
	caller, leave := context.WithCancel(ctx)
	p.native.sending = func() { sending(); leave() }
	if seen, err := p.owner.RecordSend(caller, checkID); err != nil || seen.Phase != check.Verified || p.slot.count() != 1 {
		t.Fatal(seen, err, p.slot.count())
	}
	close(p.release)
	if seen := settled(t, p.owner, checkID); seen.Attachment != check.AttachmentRecorded || p.slot.count() != 0 {
		t.Fatal(seen, p.slot.count())
	}
}

// The attachment is told for the newest settlement alone.
func TestOnlyTheNewestAttachmentIsKept(t *testing.T) {
	p := armedOne(t)
	p.fired(t, p.tick)
	later := strings.Replace(checkID, "001", "003", 1)
	if _, _, err := p.owner.Claim(ctx, later, checkDigest); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.owner.Prepare(ctx, later, statusSelection()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.owner.Arm(ctx, later); err != nil {
		t.Fatal(err)
	}
	if seen := p.observed(t); seen.Attachment != "" || seen.Settling || seen.Entry.Phase != check.Verified {
		t.Fatal(seen)
	}
}

func TestCloseCancelsAWaitingSettlementWithoutAPublication(t *testing.T) {
	for name, look := range map[string]bool{"between ticks": false, "while it looks": true} {
		t.Run(name, func(t *testing.T) {
			p := armedOne(t)
			if look {
				asked := make(chan struct{})
				p.native.confirming = func(asking context.Context) { close(asked); <-asking.Done() }
				p.tick <- time.Time{}
				<-asked
			}
			for range 2 {
				if err := p.owner.Close(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if seen := p.observed(t); seen.Settling || seen.Entry.Phase != check.DispatchIntent || p.slot.count() != 0 {
				t.Fatal(seen, p.slot.count())
			}
			p.published(t)
		})
	}
}

func TestCloseJoinsASettlementThatRecords(t *testing.T) {
	p := armedOne(t)
	p.slowly()
	p.tick <- time.Time{}
	<-p.recording
	gone, leave := context.WithCancel(context.Background())
	leave()
	if err := p.owner.Close(gone); !errors.Is(err, context.Canceled) {
		t.Fatal("closed while it records", err)
	}
	close(p.release)
	if err := p.owner.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if seen := p.observed(t); seen.Settling || seen.Attachment != check.AttachmentRecorded {
		t.Fatal(seen)
	}
}

func TestAClosedOwnerArmsNothing(t *testing.T) {
	owner, store, native, slot, _ := holding(t)
	taken(t, owner, claiming, preparing)
	if err := owner.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := arming.call(context.Background(), owner); !errors.Is(err, check.ErrRefused) ||
		native.armed != 0 || len(store.publications()) != 0 || slot.count() != 0 {
		t.Fatal(err, native.armed, store.publications(), slot.count())
	}
}

// Closed while the native armed: no permit is given, so the attempt is over, and
// Close waited for that record.
func TestACloseWhileACheckIsArmedSettlesIt(t *testing.T) {
	owner, store, native, slot, _ := holding(t)
	taken(t, owner, claiming, preparing)
	gone, leave := context.WithCancel(context.Background())
	leave()
	native.arming = func() {
		if err := owner.Close(gone); !errors.Is(err, context.Canceled) {
			t.Error("closed beside an arm", err)
		}
	}
	if err := arming.call(context.Background(), owner); !errors.Is(err, check.ErrUnknown) ||
		store.entry().Phase != check.OutcomeUnknown || slot.count() != 0 {
		t.Fatal(err, store.entry().Phase, slot.count())
	}
	if err := owner.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestCloseOfNoOwnerAndOfOneWithoutHoldsDoesNothing(t *testing.T) {
	var none *connector.ConnectionCheckOwner
	bare := connector.NewConnectionCheckOwner(nil, nil, nil, connector.ConnectionCheckScope{})
	for _, owner := range []*connector.ConnectionCheckOwner{none, bare, bare} {
		if err := owner.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
}
