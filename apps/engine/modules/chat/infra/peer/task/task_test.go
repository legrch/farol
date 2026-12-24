package task

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
	contract "github.com/legrch/farol/apps/engine/modules/task/contracts/turn"
)

var ctx = context.Background()

// scripted records the calls; a call named in held waits for its channel.
type scripted struct {
	mu        sync.Mutex
	admission string
	errs      map[string]error
	held      map[string]chan struct{}
	seen      []string
	changes   atomic.Int32
}

func (s *scripted) note(name string, detail ...any) error {
	s.mu.Lock()
	s.seen = append(s.seen, strings.TrimSpace(fmt.Sprintln(append([]any{name}, detail...)...)))
	held, err := s.held[name], s.errs[name]
	s.mu.Unlock()
	if held != nil {
		<-held
	}
	return err
}

func (s *scripted) calls() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.seen)
}

func (s *scripted) Find(_ context.Context, thread string) (string, error) {
	if err := s.note("find", thread); err != nil {
		return "", err
	}
	return s.admission, nil
}
func (s *scripted) Admit(_ context.Context, thread string, epoch uint64) (string, error) {
	if err := s.note("admit", thread, epoch); err != nil {
		return "", err
	}
	return "new", nil
}
func (s *scripted) Begin(_ context.Context, r contract.Ref) error  { return s.note("begin", r) }
func (s *scripted) Launch(_ context.Context, r contract.Ref) error { return s.note("launch", r) }
func (s *scripted) Settle(_ context.Context, r contract.Ref, result contract.Result) error {
	return s.note("settle", r, result)
}
func (s *scripted) Cancel(_ context.Context, r contract.Ref) (string, error) {
	return "ticket", s.note("cancel", r)
}
func (s *scripted) Cancelled(_ context.Context, ticket string, now uint64, result contract.Result) error {
	return s.note("cancelled", ticket, now, result)
}

func adapted(s *scripted) *Tasks {
	if s.errs == nil {
		s.errs = map[string]error{}
	}
	return New(s, func() { s.changes.Add(1) })
}

var done = peer.TaskAnswer{Outcome: peer.TaskDone}

func TestBeginAdmitsAThreadThatHasNoTask(t *testing.T) {
	for admission, want := range map[string][]string{
		"":    {"find t", "admit t 2"},
		"old": {"find t", "begin {t old 2}"},
	} {
		s := &scripted{admission: admission}
		got := adapted(s).Begin(ctx, "t", 2)
		named := admission
		if named == "" {
			named = "new"
		}
		if got != (peer.TaskBegun{Answer: done, Admission: named}) || !slices.Equal(s.calls(), want) {
			t.Fatal(got, s.calls())
		}
	}
}

func TestEveryCallNamesItsTurnAndResult(t *testing.T) {
	s := &scripted{}
	a := adapted(s)
	task := peer.TaskTurn{Thread: "t", Admission: "a", Epoch: 3}
	ticket := a.StartCancel(ctx, task)
	for name, got := range map[string]peer.TaskAnswer{
		"launch":  a.Launch(ctx, task),
		"idle":    a.Settle(ctx, task, turn.TaskIdle),
		"unknown": a.Settle(ctx, task, turn.TaskUnknown),
		"nothing": a.Settle(ctx, task, turn.TaskUntouched),
		"stopped": a.FinishCancel(ctx, peer.TaskCancel{Turn: task, Ticket: ticket.Ticket, Now: 4, Result: turn.TaskCancelled}),
		"doubt":   a.FinishCancel(ctx, peer.TaskCancel{Turn: task, Ticket: ticket.Ticket, Now: 4, Result: turn.TaskUnknown}),
	} {
		if got != done {
			t.Fatal(name, got)
		}
	}
	if ticket != (peer.TaskTicket{Answer: done, Ticket: "ticket"}) {
		t.Fatal(ticket)
	}
	calls := s.calls()
	for _, want := range []string{"cancel {t a 3}", "launch {t a 3}", "settle {t a 3} completed",
		"settle {t a 3} outcome_unknown", "cancelled ticket 4 cancelled", "cancelled ticket 4 outcome_unknown"} {
		if !slices.Contains(calls, want) {
			t.Fatal(want, calls)
		}
	}
	if slices.Contains(calls, "settle {t a 3} cancelled") {
		t.Fatal(calls)
	}
}

// Refused only where the owner says nothing was written.
func TestAFailureIsRefusedOnlyWhenNothingWasWritten(t *testing.T) {
	for _, row := range []struct {
		err  error
		want peer.TaskAnswer
	}{
		{&contract.Failure{Code: "TASK_TURN_STALE"}, peer.TaskAnswer{Outcome: peer.TaskRefused, Code: "TASK_TURN_STALE"}},
		{&contract.Failure{Code: "TASK_STATE_UNCONFIRMED", Unproven: true},
			peer.TaskAnswer{Outcome: peer.TaskUnreadable, Code: "TASK_STATE_UNCONFIRMED"}},
		{&contract.Failure{Unproven: true}, unreadable},
		{errors.New("unnamed"), unreadable},
	} {
		s := &scripted{admission: "a", errs: map[string]error{"begin": row.err, "admit": row.err, "launch": row.err,
			"settle": row.err, "cancel": row.err, "cancelled": row.err}}
		a := adapted(s)
		task := peer.TaskTurn{Thread: "t", Admission: "a", Epoch: 1}
		for name, got := range map[string]peer.TaskAnswer{
			"begin": a.Begin(ctx, "t", 1).Answer, "launch": a.Launch(ctx, task), "settle": a.Settle(ctx, task, turn.TaskIdle),
			"start": a.StartCancel(ctx, task).Answer, "finish": a.FinishCancel(ctx, peer.TaskCancel{Turn: task}),
		} {
			if got != row.want {
				t.Fatal(row.err, name, got)
			}
		}
		s.admission = ""
		if got := a.Begin(ctx, "t", 1); got != (peer.TaskBegun{Answer: row.want}) {
			t.Fatal(row.err, got)
		}
	}
}

func TestAReadThatFailedWroteNothing(t *testing.T) {
	s := &scripted{errs: map[string]error{"find": &contract.Failure{Code: "TASK_STATE_UNAVAILABLE", Unproven: true}}}
	got := adapted(s).Begin(ctx, "t", 1)
	want := peer.TaskBegun{Answer: peer.TaskAnswer{Outcome: peer.TaskRefused, Code: "TASK_STATE_UNAVAILABLE"}}
	if got != want || !slices.Equal(s.calls(), []string{"find t"}) {
		t.Fatal(got, s.calls())
	}
}

// Past the bound the answer is unreadable and names the admission; the call
// runs on, the thread's next call waits behind it and another thread does not.
func TestACallPastItsBoundIsUnreadableAndKeepsItsPlace(t *testing.T) {
	release := make(chan struct{})
	s := &scripted{admission: "a", held: map[string]chan struct{}{"begin": release}}
	a := adapted(s)
	a.bound = 20 * time.Millisecond
	if got := a.Begin(ctx, "t", 1); got != (peer.TaskBegun{Answer: unreadable, Admission: "a"}) {
		t.Fatal(got)
	}
	task := peer.TaskTurn{Thread: "t", Admission: "a", Epoch: 1}
	if got := a.Settle(ctx, task, turn.TaskIdle); got != unreadable {
		t.Fatal(got)
	}
	if got := a.Launch(ctx, peer.TaskTurn{Thread: "u", Admission: "a", Epoch: 1}); got != done {
		t.Fatal(got)
	}
	if calls := s.calls(); !slices.Equal(calls, []string{"find t", "begin {t a 1}", "launch {u a 1}"}) {
		t.Fatal(calls)
	}
	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(s.calls(), "settle {t a 1} completed") {
		if time.Now().After(deadline) {
			t.Fatal("the waiting call was never made", s.calls())
		}
		time.Sleep(time.Millisecond)
	}
	for {
		a.mu.Lock()
		left := len(a.last)
		a.mu.Unlock()
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("a line was kept", left)
		}
		time.Sleep(time.Millisecond)
	}
}

// A call that was given up on does not take its caller's cancellation.
func TestACancelledCallerDoesNotStopTheWrite(t *testing.T) {
	gone, cancel := context.WithCancel(ctx)
	cancel()
	s := &scripted{}
	if got := adapted(s).Settle(gone, peer.TaskTurn{Thread: "t"}, turn.TaskIdle); got != done {
		t.Fatal(got)
	}
}

// short is an adapter whose bound passes at once for a held call.
func short(s *scripted) *Tasks {
	a := adapted(s)
	a.bound = 20 * time.Millisecond
	return a
}

// settled waits for every call, also those past their bound.
func settled(t *testing.T, a *Tasks) {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.Wait(deadline); err != nil {
		t.Fatal(err)
	}
}

// open: Wait does not end while a call is held.
func open(t *testing.T, a *Tasks) {
	t.Helper()
	deadline, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if err := a.Wait(deadline); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

// Given up before its write, a Begin is refused and never writes: in its read,
// whether or not the thread has a task.
func TestABeginGivenUpInItsReadNeverWrites(t *testing.T) {
	for _, admission := range []string{"", "old"} {
		release := make(chan struct{})
		s := &scripted{admission: admission, held: map[string]chan struct{}{"find": release}}
		a := short(s)
		if got := a.Begin(ctx, "t", 1); got != (peer.TaskBegun{Answer: unwritten}) {
			t.Fatal(got)
		}
		open(t, a)
		close(release)
		settled(t, a)
		if calls := s.calls(); !slices.Equal(calls, []string{"find t"}) || s.changes.Load() != 0 {
			t.Fatal(admission, calls, s.changes.Load())
		}
	}
}

// Behind an earlier call of its thread, a Begin given up is not even started.
func TestABeginGivenUpBehindAnEarlierCallNeverStarts(t *testing.T) {
	release := make(chan struct{})
	s := &scripted{admission: "a", held: map[string]chan struct{}{"settle": release}}
	a := short(s)
	if got := a.Settle(ctx, peer.TaskTurn{Thread: "t", Admission: "a", Epoch: 1}, turn.TaskIdle); got != unreadable {
		t.Fatal(got)
	}
	if got := a.Begin(ctx, "t", 2); got != (peer.TaskBegun{Answer: unwritten}) {
		t.Fatal(got)
	}
	close(release)
	settled(t, a)
	// The settlement ended after its answer, so it is announced.
	if calls := s.calls(); !slices.Equal(calls, []string{"settle {t a 1} completed"}) || s.changes.Load() != 1 {
		t.Fatal(calls, s.changes.Load())
	}
}

// Past its bound inside its write, a Begin is unreadable. A thread with a task
// names it at once; the write ends on its own and is announced.
func TestABlockedBeginIsUnreadableAndNamed(t *testing.T) {
	release := make(chan struct{})
	s := &scripted{admission: "a", held: map[string]chan struct{}{"begin": release}}
	a := short(s)
	if got := a.Begin(ctx, "t", 1); got != (peer.TaskBegun{Answer: unreadable, Admission: "a"}) {
		t.Fatal(got)
	}
	open(t, a)
	if s.changes.Load() != 0 {
		t.Fatal("announced before the write ended")
	}
	close(release)
	settled(t, a)
	if s.changes.Load() != 1 {
		t.Fatal(s.changes.Load())
	}
}

// A blocked admission names none yet: Late yields it once the write ends, and
// nothing when the write made none.
func TestABlockedAdmitNamesItsAdmissionLate(t *testing.T) {
	for made, failure := range map[string]error{"new": nil, "": &contract.Failure{Unproven: true}} {
		release := make(chan struct{})
		s := &scripted{held: map[string]chan struct{}{"admit": release}, errs: map[string]error{"admit": failure}}
		a := short(s)
		got := a.Begin(ctx, "t", 1)
		if got.Answer != unreadable || got.Admission != "" || got.Late == nil {
			t.Fatal(got)
		}
		select {
		case early := <-got.Late:
			t.Fatal("named before the write ended", early)
		default:
		}
		close(release)
		select {
		case admission := <-got.Late:
			if admission != made {
				t.Fatal(admission, made)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("never named")
		}
		settled(t, a)
		if s.changes.Load() != 1 {
			t.Fatal(s.changes.Load())
		}
	}
}

// Only a write that outlasted its bound is announced: none in time, and no
// ticket, which writes nothing.
func TestOnlyALateWriteIsAnnounced(t *testing.T) {
	release := make(chan struct{})
	s := &scripted{admission: "a", held: map[string]chan struct{}{"cancel": release}}
	a := short(s)
	task := peer.TaskTurn{Thread: "t", Admission: "a", Epoch: 1}
	if got := a.Launch(ctx, task); got != done {
		t.Fatal(got)
	}
	if got := a.StartCancel(ctx, task); got.Answer != unreadable {
		t.Fatal(got)
	}
	close(release)
	settled(t, a)
	if s.changes.Load() != 0 {
		t.Fatal(s.changes.Load())
	}
}
