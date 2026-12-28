package custody

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	fakes "github.com/legrch/farol/pkg/fake"
)

// paced tells each timer the wait asks for, so that a test goes on only once the
// wait rests.
type paced struct {
	fakes.Timers
	asked chan time.Duration
	count int
}

func (p *paced) Timer(d time.Duration) (<-chan time.Time, func() bool) {
	due, stop := p.Timers.Timer(d)
	p.asked <- d
	return due, stop
}

// next is the index of the next timer, which must be of d.
func (p *paced) next(t *testing.T, d time.Duration) int {
	t.Helper()
	select {
	case got := <-p.asked:
		if got != d {
			t.Fatal("a timer of", got, "want", d)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no timer was asked for")
	}
	p.count++
	return p.count - 1
}

func (p *paced) fire(t *testing.T, i int) {
	t.Helper()
	if !p.Fire(i, time.Time{}) {
		t.Fatal("timer", i, "does not run")
	}
}

// confirmation is one Confirm under way.
type confirmation struct {
	timers *paced
	limit  int
	out    chan *ConfirmResult
	cancel context.CancelFunc
}

func timed(s *Service) *paced {
	timers := &paced{asked: make(chan time.Duration, 16)}
	s.deps.Timers = timers
	return timers
}

func confirming(t *testing.T, s *Service, timers *paced, scope connector.AppScope) confirmation {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	c := confirmation{timers: timers, out: make(chan *ConfirmResult, 1), cancel: cancel}
	go func() {
		out, err := s.Confirm(ctx, ConfirmCommand{Scope: scope})
		if err != nil {
			t.Error(err)
		}
		c.out <- out
	}()
	c.limit = timers.next(t, 45*time.Second)
	return c
}

// rests is the pause the wait is in.
func (c confirmation) rests(t *testing.T) int {
	t.Helper()
	return c.timers.next(t, time.Second)
}

func (c confirmation) ends(t *testing.T, status Status, code string) {
	t.Helper()
	select {
	case out := <-c.out:
		want(t, out.Outcome, status, code)
		if (out.Evidence != nil) != (status == Done) || out.Evidence != nil && out.Evidence.ReceiptSHA256 != receipt {
			t.Fatal("evidence", out.Evidence)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the wait did not end")
	}
}

const unconfirmed = "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"

func (f *fake) wrote() int {
	count := 0
	for _, call := range f.calls {
		if call == "attach" {
			count++
		}
	}
	return count
}

func TestAProofThatIsThereIsRecordedAtOnce(t *testing.T) {
	s, f := service(t)
	proven(f)
	timers := timed(s)
	confirming(t, s, timers, asked()).ends(t, Done, "")
	if !slices.Equal(f.calls, []string{"proof", "proof", "attach"}) || len(timers.asked) != 0 {
		t.Fatal(f.calls, len(timers.asked))
	}
}

func TestALateProofIsLookedForEverySecond(t *testing.T) {
	s, f := service(t)
	proven(f)
	late := f.proof
	f.proof = nil
	c := confirming(t, s, timed(s), asked())
	for range 3 {
		c.timers.fire(t, c.rests(t))
	}
	pause := c.rests(t)
	f.proof = late
	c.timers.fire(t, pause)
	c.ends(t, Done, "")
	if f.wrote() != 1 {
		t.Fatal(f.calls)
	}
}

func TestOnlyTheProofOfTheScopeEndsTheWait(t *testing.T) {
	other := "22222222-2222-4222-8222-222222222222"
	for name, spoil := range map[string]func(*capability.VerificationProof){
		"another challenge": func(p *capability.VerificationProof) { p.ChallengeSHA256 = receipt },
		"another folder":    func(p *capability.VerificationProof) { p.WorkspaceID = &other },
		"no folder":         func(p *capability.VerificationProof) { p.WorkspaceID = nil },
	} {
		t.Run(name, func(t *testing.T) {
			s, f := service(t)
			proven(f)
			own, foreign := *f.proof, *f.proof
			spoil(&foreign)
			f.proof = &foreign
			c := confirming(t, s, timed(s), asked())
			pause := c.rests(t)
			if f.wrote() != 0 {
				t.Fatal("recorded", f.calls)
			}
			f.proof = &own
			c.timers.fire(t, pause)
			c.ends(t, Done, "")
		})
	}
}

// A check over no folder is proved by a proof over none, and by no other.
func TestACheckOverNoFolderIsConfirmed(t *testing.T) {
	s, f := service(t)
	proven(f)
	f.document = f.document.With("computer.workspaces", []any{})
	scope := asked()
	scope.WorkspaceID = nil
	c := confirming(t, s, timed(s), scope)
	pause := c.rests(t)
	f.proof.WorkspaceID = nil
	c.timers.fire(t, pause)
	select {
	case out := <-c.out:
		want(t, out.Outcome, Done, "")
		if out.Evidence == nil || out.Evidence.WorkspaceID != nil {
			t.Fatal(out.Evidence)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the wait did not end")
	}
}

func TestSettingsThatMovedEndTheWaitWithNothingRecorded(t *testing.T) {
	moves := map[string]func(*fake){
		"app":       func(f *fake) { f.document = f.document.With("connectors.secureMcp.chatgptApp.name", "Other") },
		"tunnel":    func(f *fake) { f.document = f.document.With("connectors.secureMcp.tunnelId", "tunnel_other") },
		"computer":  func(f *fake) { f.document = f.document.With("computer.generation", uint64(9)) },
		"challenge": func(f *fake) { f.document = f.document.With("connectors.secureMcp.challenge.challengeSha256", receipt) },
		"unshown":   func(f *fake) { f.document = nil },
	}
	for name, move := range moves {
		t.Run(name+" before the proof", func(t *testing.T) {
			s, f := service(t)
			proven(f)
			arrived := f.proof
			f.proof = nil
			c := confirming(t, s, timed(s), asked())
			pause := c.rests(t)
			// The proof came too: the settings are looked at first.
			move(f)
			f.proof = arrived
			c.timers.fire(t, pause)
			c.ends(t, Unknown, unconfirmed)
			if !slices.Equal(f.calls, []string{"proof"}) {
				t.Fatal(f.calls)
			}
		})
		t.Run(name+" after the proof", func(t *testing.T) {
			s, f := service(t)
			proven(f)
			f.onProof = func() { move(f) }
			confirming(t, s, timed(s), asked()).ends(t, Unknown, unconfirmed)
			if !slices.Equal(f.calls, []string{"proof"}) {
				t.Fatal(f.calls)
			}
		})
	}
}

// The record is judged once more where nothing came: that look also takes what
// arrived while this Mac slept.
func TestAWaitThatRanOutIsJudgedOnce(t *testing.T) {
	s, f := service(t)
	f.running = true
	c := confirming(t, s, timed(s), asked())
	c.rests(t)
	c.timers.fire(t, c.limit)
	c.ends(t, Unknown, unconfirmed)
	if !slices.Equal(f.calls, []string{"proof", "proof"}) {
		t.Fatal(f.calls)
	}

	s, f = service(t)
	proven(f)
	arrived := f.proof
	f.proof = nil
	c = confirming(t, s, timed(s), asked())
	c.rests(t)
	f.proof = arrived
	c.timers.fire(t, c.limit)
	c.ends(t, Done, "")
	if f.wrote() != 1 {
		t.Fatal(f.calls)
	}
}

func TestAnAttachmentThatStandsIsAnsweredWhereNoProofCame(t *testing.T) {
	s, f := service(t)
	proven(f)
	scope := asked()
	want(t, attach(t, s, AttachCommand{Scope: &scope}).Outcome, Done, "")
	f.proof = nil
	c := confirming(t, s, timed(s), scope)
	c.rests(t)
	c.timers.fire(t, c.limit)
	c.ends(t, Done, "")
	if f.wrote() != 1 {
		t.Fatal(f.calls)
	}
}

func TestAProofThatCannotBeReadEndsTheWait(t *testing.T) {
	s, f := service(t)
	f.running, f.proofErr = true, errors.New("lost")
	timers := timed(s)
	confirming(t, s, timers, asked()).ends(t, Unknown, unconfirmed)
	if !slices.Equal(f.calls, []string{"proof", "proof"}) || len(timers.asked) != 0 {
		t.Fatal(f.calls)
	}
}

// A read that stalls has no more than the whole wait, and only one is out.
func TestAStalledReadEndsWithTheWait(t *testing.T) {
	s, f := service(t)
	proven(f)
	read := make(chan struct{})
	f.reading = func(ctx context.Context) error {
		f.reading = nil
		close(read)
		<-ctx.Done()
		return ctx.Err()
	}
	c := confirming(t, s, timed(s), asked())
	<-read
	c.timers.fire(t, c.limit)
	c.ends(t, Done, "")
	if !slices.Equal(f.calls, []string{"proof", "proof", "attach"}) {
		t.Fatal(f.calls)
	}
}

func TestACallerThatLeavesTheWaitRecordsNothing(t *testing.T) {
	s, f := service(t)
	proven(f)
	arrived := f.proof
	f.proof = nil
	c := confirming(t, s, timed(s), asked())
	c.rests(t)
	f.proof = arrived
	c.cancel()
	c.ends(t, Unknown, unconfirmed)
	if !slices.Equal(f.calls, []string{"proof"}) {
		t.Fatal(f.calls)
	}

	// It leaves while the proof is read, which then arrives all the same.
	s, f = service(t)
	proven(f)
	left := make(chan struct{})
	f.reading = func(ctx context.Context) error {
		close(left)
		<-ctx.Done()
		return nil
	}
	c = confirming(t, s, timed(s), asked())
	<-left
	c.cancel()
	c.ends(t, Unknown, unconfirmed)
	if !slices.Equal(f.calls, []string{"proof"}) {
		t.Fatal(f.calls)
	}
}

// Another command has the turn when the proof comes, and the caller leaves before
// the record gets it.
func TestACallerThatLeavesTheQueueForTheRecordRecordsNothing(t *testing.T) {
	s, f := service(t)
	proven(f)
	slot := &toldSlot{asked: make(chan struct{})}
	s.deps.Slot = slot
	s.turn.lock()
	c := confirming(t, s, timed(s), asked())
	// The wait is over: only the turn is still missing.
	<-slot.asked
	c.cancel()
	c.ends(t, Unknown, unconfirmed)
	s.turn.unlock()
	if f.wrote() != 0 || slot.held != 0 {
		t.Fatal(f.calls, slot.held)
	}

	// Both at once: the caller that left is seen though the turn is free.
	left, cancel := context.WithCancel(t.Context())
	cancel()
	for range 50 {
		if s.turn.enter(left) {
			t.Fatal("entered for a caller that left")
		}
	}
	if !s.turn.enter(t.Context()) {
		t.Fatal("the turn was kept")
	}
}

func TestAScopeWithoutItsAppConfirmsNothing(t *testing.T) {
	s, f := service(t)
	proven(f)
	scope := asked()
	scope.AppName = ""
	out, err := s.Confirm(t.Context(), ConfirmCommand{Scope: scope})
	if err != nil {
		t.Fatal(err)
	}
	want(t, out.Outcome, Unknown, unconfirmed)
	if len(f.calls) != 0 {
		t.Fatal(f.calls)
	}
}

func TestARecordThatBeganIsFinishedForACallerThatLeft(t *testing.T) {
	s, f := service(t)
	proven(f)
	ctx, cancel := context.WithCancel(t.Context())
	reads := 0
	f.onProof = func() {
		if reads++; reads == 2 {
			cancel()
		}
	}
	timed(s)
	out, err := s.Confirm(ctx, ConfirmCommand{Scope: asked()})
	if err != nil {
		t.Fatal(err)
	}
	want(t, out.Outcome, Done, "")
	if f.wrote() != 1 {
		t.Fatal(f.calls)
	}
}

// oneSlot is the connector's slot. It notes how often it was claimed for a check.
type oneSlot struct {
	taken         bool
	claimed, held int
}

func (s *oneSlot) Check() (func(), bool) {
	s.claimed++
	if s.taken {
		return nil, false
	}
	s.held++
	return func() { s.held-- }, true
}
func (*oneSlot) Send() (func(), bool)       { panic("confirm grants no Send") }
func (*oneSlot) Hold(func()) (func(), bool) { panic("confirm grants no Send") }

// toldSlot tells its first claim.
type toldSlot struct {
	oneSlot
	asked chan struct{}
}

func (s *toldSlot) Check() (func(), bool) {
	release, free := s.oneSlot.Check()
	close(s.asked)
	return release, free
}

func TestTheSlotIsClaimedAloneForTheRecord(t *testing.T) {
	for _, taken := range []bool{false, true} {
		s, f := service(t)
		proven(f)
		slot := &oneSlot{taken: taken}
		s.deps.Slot = slot
		arrived := f.proof
		f.proof = nil
		c := confirming(t, s, timed(s), asked())
		pause := c.rests(t)
		if slot.claimed != 0 {
			t.Fatal("the wait claimed the slot")
		}
		f.proof = arrived
		reads := 0
		f.onProof = func() {
			// The wait reads first, and the record then under the slot.
			if reads != slot.held {
				t.Error("read", reads, "with the slot held", slot.held)
			}
			reads++
		}
		c.timers.fire(t, pause)
		if taken {
			c.ends(t, Unknown, unconfirmed)
		} else {
			c.ends(t, Done, "")
		}
		if slot.claimed != 1 || slot.held != 0 || (f.wrote() == 1) == taken {
			t.Fatal(slot, f.calls)
		}
	}
}

func TestWhatTheRecordRefusesIsUnknown(t *testing.T) {
	for name, c := range map[string]struct {
		script func(*fake)
		code   string
	}{
		"stopped":         {func(f *fake) { f.running = false }, unconfirmed},
		"no receipt":      {func(f *fake) { f.proof.ReceiptSHA256 = "" }, unconfirmed},
		"other build":     {func(f *fake) { f.proof.BuildID = receipt }, unconfirmed},
		"other connector": {func(f *fake) { f.proof.ConnectorGeneration = "3" }, unconfirmed},
		"write refused":   {func(f *fake) { f.answers["attach"] = capability.RecordRefused }, unconfirmed},
		// A write that may have happened keeps its own code.
		"write unknown": {func(f *fake) { f.answers["attach"] = capability.RecordUnknown }, "SETTINGS_WRITE_FAILED"},
	} {
		t.Run(name, func(t *testing.T) {
			s, f := service(t)
			proven(f)
			c.script(f)
			confirming(t, s, timed(s), asked()).ends(t, Unknown, c.code)
		})
	}
}

func TestTheWaitHoldsNoCommandBack(t *testing.T) {
	s, f := service(t)
	proven(f)
	arrived := f.proof
	f.proof = nil
	c := confirming(t, s, timed(s), asked())
	pause := c.rests(t)
	begun, err := s.Begin(t.Context(), BeginQuery{})
	if err != nil {
		t.Fatal(err)
	}
	want(t, begun.Outcome, Done, "")
	cleared, err := s.Clear(t.Context(), ClearCommand{Scope: asked()})
	if err != nil {
		t.Fatal(err)
	}
	want(t, cleared.Outcome, Done, "")
	f.proof = arrived
	c.timers.fire(t, pause)
	c.ends(t, Done, "")
}

func TestTwoConfirmationsOfOneCheckWriteOnce(t *testing.T) {
	s, f := service(t)
	proven(f)
	arrived := f.proof
	f.proof = nil
	timers := timed(s)
	first := confirming(t, s, timers, asked())
	one := first.rests(t)
	second := confirming(t, s, timers, asked())
	other := second.rests(t)
	f.proof = arrived
	timers.fire(t, one)
	first.ends(t, Done, "")
	timers.fire(t, other)
	second.ends(t, Done, "")
	if f.wrote() != 1 {
		t.Fatal(f.calls)
	}
}
