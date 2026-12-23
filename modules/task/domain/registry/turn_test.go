package registry

import "testing"

// running is a registry with one running task, "t", as a thread's first turn
// admits it.
func running(t *testing.T) Registry {
	t.Helper()
	return ok(t)(Registry{}.AdmitThread("t", "turn-t"))
}

// began is a turn admitted and in flight, in today's order.
func began(t *testing.T, r Registry, id string, epoch uint64) Registry {
	t.Helper()
	return ok(t)(ok(t)(r.Open(id, epoch)).Launch(id, epoch))
}

func ticket(t *testing.T, r Registry, epoch uint64) Ticket {
	t.Helper()
	found, err := r.ticket("t", epoch)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func cancel(t *testing.T, r Registry, epoch uint64) Ticket {
	t.Helper()
	found, err := r.StartCancel("t", epoch)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func is(t *testing.T, r Registry, want Lifecycle) {
	t.Helper()
	if task, _ := r.Task("t"); task.Lifecycle != want {
		t.Fatalf("lifecycle %q, want %q", task.Lifecycle, want)
	}
}

func flight(t *testing.T, r Registry, want bool) {
	t.Helper()
	if task, _ := r.Task("t"); task.TurnInFlight != want {
		t.Fatalf("in flight %v, want %v", task.TurnInFlight, want)
	}
}

func TestSettleWritesTheResultOfATurnNobodyCancelled(t *testing.T) {
	r := began(t, running(t), "t", 1)
	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	is(t, r, Idle)
	r = began(t, r, "t", 2)
	is(t, r, Running)
	r = ok(t)(r.Settle("t", 2, TurnUnknown))
	is(t, r, Unknown)
}

func TestACancelTakesTheRoutesEpoch(t *testing.T) {
	r := running(t)
	if got := ticket(t, r, 0); got != (Ticket{TaskID: "t", TurnID: "turn-t"}) {
		t.Fatalf("%+v", got)
	}
	r = began(t, r, "t", 1)
	if got := ticket(t, r, 1); got != (Ticket{TaskID: "t", TurnID: "turn-t", Epoch: 1, InFlight: true}) {
		t.Fatalf("%+v", got)
	}
	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	// The settled turn's epoch is still the route's.
	if got := ticket(t, r, 1); got != (Ticket{TaskID: "t", TurnID: "turn-t", Epoch: 1, Settled: true}) {
		t.Fatalf("%+v", got)
	}
}

func TestACancelBeforeAnyTurnIsAppliedAsItIs(t *testing.T) {
	r := running(t)
	first := cancel(t, r, 0)
	cancelled := ok(t)(r.FinishCancel(first, 0, CancelConfirmed))
	is(t, cancelled, Cancelled)
	is(t, ok(t)(cancelled.FinishCancel(first, 0, CancelUnknown)), Unknown)
	is(t, ok(t)(r.FinishCancel(first, 0, CancelUnknown)), Unknown)
}

func TestATurnStaysUnknownAfterItsUnknownCancel(t *testing.T) {
	r := began(t, running(t), "t", 1)
	r = ok(t)(r.FinishCancel(cancel(t, r, 1), 1, CancelUnknown))
	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	is(t, r, Unknown)
	// Neither a second report of the end nor an idle page says otherwise.
	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	is(t, r, Unknown)
	is(t, ok(t)(r.Observe("t", ActivityIdle)), Unknown)
	// The next turn starts clean.
	r = began(t, r, "t", 2)
	r = ok(t)(r.Settle("t", 2, TurnCompleted))
	is(t, r, Idle)
}

func TestACancelNeverOverwritesATurnThatSettledBeforeIt(t *testing.T) {
	for _, state := range []TurnResult{TurnCompleted, TurnUnknown} {
		r := began(t, running(t), "t", 1)
		r = ok(t)(r.Settle("t", 1, state))
		late := ticket(t, r, 1)
		refused(t, r, ErrStale)(r.FinishCancel(late, 1, CancelConfirmed))
		refused(t, r, ErrStale)(r.FinishCancel(late, 1, CancelUnknown))
		// Also when the page is still seen busy after the end, so that a Cancel
		// is offered and issued.
		r = ok(t)(r.Observe("t", ActivityRunning))
		late = cancel(t, r, 1)
		refused(t, r, ErrStale)(r.FinishCancel(late, 1, CancelConfirmed))
		refused(t, r, ErrStale)(r.FinishCancel(late, 1, CancelUnknown))
		is(t, r, Running)
	}
}

func TestAConfirmedCancelStandsOverTheAbortsSettlement(t *testing.T) {
	begun := began(t, running(t), "t", 1)
	first := cancel(t, begun, 1)

	settledFirst := ok(t)(begun.Settle("t", 1, TurnUnknown))
	is(t, settledFirst, Unknown)
	settledFirst = ok(t)(settledFirst.FinishCancel(first, 1, CancelConfirmed))
	is(t, settledFirst, Cancelled)
	is(t, ok(t)(settledFirst.Settle("t", 1, TurnUnknown)), Cancelled)

	cancelledFirst := ok(t)(begun.FinishCancel(first, 1, CancelConfirmed))
	cancelledFirst = ok(t)(cancelledFirst.Settle("t", 1, TurnUnknown))
	is(t, cancelledFirst, Cancelled)
}

func TestAnUnknownOrStaleCancelDoesNotOverwriteAnotherResult(t *testing.T) {
	r := began(t, running(t), "t", 1)
	old := cancel(t, r, 1)
	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	refused(t, r, ErrStale)(r.FinishCancel(old, 1, CancelUnknown))
	r = began(t, r, "t", 2)
	refused(t, r, ErrStale)(r.FinishCancel(old, 2, CancelConfirmed))
	refused(t, r, ErrStale)(r.FinishCancel(old, 2, CancelUnknown))
	// The replacing turn's own end is not skipped.
	is(t, ok(t)(r.Settle("t", 2, TurnCompleted)), Idle)
}

func TestACancelFromBeforeAnyTurnWritesNothingOnceOneIsAdmitted(t *testing.T) {
	early := ticket(t, running(t), 0)
	r := began(t, running(t), "t", 1)
	refused(t, r, ErrStale)(r.FinishCancel(early, 1, CancelConfirmed))
	refused(t, r, ErrStale)(r.FinishCancel(early, 1, CancelUnknown))

	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	late := ticket(t, r, 1)
	refused(t, r, ErrStale)(r.FinishCancel(late, 1, CancelConfirmed))
	r = began(t, r, "t", 2)
	refused(t, r, ErrStale)(r.FinishCancel(late, 2, CancelConfirmed))
}

func TestACancelWritesNothingAfterASuccessorRanAndEnded(t *testing.T) {
	r := began(t, running(t), "t", 1)
	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	old := ticket(t, r, 1)
	if old.InFlight {
		t.Fatal(old)
	}
	r = began(t, r, "t", 2)
	r = ok(t)(r.Settle("t", 2, TurnCompleted))
	if ticket(t, r, 2).InFlight {
		t.Fatal("a settled turn in flight")
	}
	refused(t, r, ErrStale)(r.FinishCancel(old, 2, CancelConfirmed))
	refused(t, r, ErrStale)(r.FinishCancel(old, 2, CancelUnknown))
	is(t, r, Idle)
}

// A Cancel of no turn: a page's own work, before the first turn or after one
// ended.
func TestACancelOfNoTurn(t *testing.T) {
	ended := ok(t)(began(t, running(t), "t", 1).Settle("t", 1, TurnCompleted))
	ended = ok(t)(ended.Observe("t", ActivityRunning))
	given := cancel(t, ended, 0)
	if given != (Ticket{TaskID: "t", TurnID: "turn-t", After: 1}) {
		t.Fatalf("%+v", given)
	}
	cancelled := ok(t)(ended.FinishCancel(given, 0, CancelConfirmed))
	is(t, cancelled, Cancelled)
	// It recorded nothing of a turn: the ended one still refuses a late end of
	// another, and the next one starts clean.
	if cancelled.entries[0].turn != ended.entries[0].turn {
		t.Fatalf("%+v", cancelled.entries[0].turn)
	}
	next := began(t, cancelled, "t", 2)
	is(t, next, Running)
	is(t, ok(t)(next.Settle("t", 2, TurnCompleted)), Idle)
	is(t, ok(t)(ended.FinishCancel(given, 0, CancelUnknown)), Unknown)
}

func TestACancelOfNoTurnLeavesAnOpenTurnAlone(t *testing.T) {
	marked := ok(t)(running(t).Open("t", 1))
	for _, open := range []Registry{marked, ok(t)(marked.Launch("t", 1))} {
		if _, err := open.StartCancel("t", 0); err != ErrStale {
			t.Fatal(err)
		}
	}
}

func TestACancelOfNoTurnWritesNothingOnceATurnWasOpened(t *testing.T) {
	ended := ok(t)(began(t, running(t), "t", 1).Settle("t", 1, TurnCompleted))
	given := cancel(t, ok(t)(ended.Observe("t", ActivityRunning)), 0)
	open := began(t, ended, "t", 2)
	over := ok(t)(open.Settle("t", 2, TurnCompleted))
	for _, later := range []Registry{open, over} {
		refused(t, later, ErrStale)(later.FinishCancel(given, 0, CancelConfirmed))
		refused(t, later, ErrStale)(later.FinishCancel(given, 0, CancelUnknown))
	}
}

// The route advances its epoch before the admission ends: a Cancel started
// before is stale already, and one started during it is for the new turn.
func TestTheEpochOfAnAdmissionThatHasNotFinished(t *testing.T) {
	r := running(t)
	before := ticket(t, r, 0)
	refused(t, r, ErrStale)(r.FinishCancel(before, 1, CancelUnknown))
	during := cancel(t, r, 1)
	if during != (Ticket{TaskID: "t", TurnID: "turn-t", Epoch: 1, InFlight: true}) {
		t.Fatalf("%+v", during)
	}
	r = ok(t)(r.FinishCancel(during, 1, CancelUnknown))
	is(t, ok(t)(r.Settle("t", 1, TurnCompleted)), Unknown)
	// The Cancel recorded the epoch and opened nothing.
	refused(t, r, ErrStale)(r.Launch("t", 1))
	// Marking and putting that turn in flight keeps what its Cancel recorded.
	r = began(t, r, "t", 1)
	is(t, r, Unknown)
	is(t, ok(t)(r.Settle("t", 1, TurnCompleted)), Unknown)
}

func TestACancelBeforeTheAdmissionCompletesKeepsItsResult(t *testing.T) {
	for result, want := range map[CancelResult]Lifecycle{CancelConfirmed: Cancelled, CancelUnknown: Unknown} {
		r := began(t, running(t), "t", 1)
		r = ok(t)(r.Settle("t", 1, TurnCompleted))
		r = ok(t)(r.Open("t", 2))
		is(t, r, Running)
		flight(t, r, false)
		r = ok(t)(r.FinishCancel(cancel(t, r, 2), 2, result))
		is(t, r, want)
		// Neither a repeated mark nor the admission's end takes the result back.
		is(t, ok(t)(r.Open("t", 2)), want)
		r = ok(t)(r.Launch("t", 2))
		is(t, r, want)
		flight(t, r, true)
		r = ok(t)(r.Settle("t", 2, TurnCompleted))
		is(t, r, want)
		flight(t, r, false)
	}
}

// A task still unknown from before can be cancelled as soon as the route has
// advanced, so a Cancel can be recorded even before the mark arrives.
func TestOpenKeepsWhatIsAlreadyRecordedOfItsEpoch(t *testing.T) {
	for result, want := range map[CancelResult]Lifecycle{CancelConfirmed: Cancelled, CancelUnknown: Unknown} {
		r := ok(t)(running(t).Observe("t", ActivityUnknown))
		r = ok(t)(r.FinishCancel(cancel(t, r, 1), 1, result))
		r = ok(t)(r.Open("t", 1))
		is(t, r, want)
		r = ok(t)(r.Launch("t", 1))
		is(t, r, want)
	}
	// A settled turn is not marked running again either.
	r := began(t, running(t), "t", 1)
	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	is(t, ok(t)(r.Open("t", 1)), Idle)
}

// Today a turn refused after its mark stays running with nothing in flight
// (apps/desktop/task/context.ts:199-201, surface.ts:116-123, turns.ts:114), so
// there is no transition that undoes the mark.
func TestAnAdmissionThatFailsAfterItsMarkStaysRunning(t *testing.T) {
	r := admit(t, Registry{}, 1)
	r = ok(t)(r.Open("task-1", 1))
	r = ok(t)(r.Window("task-1", false))
	if task, _ := r.Task("task-1"); task.Lifecycle != Running || task.TurnInFlight {
		t.Fatalf("%+v", task)
	}
	r = began(t, r, "task-1", 2)
	if task, _ := r.Task("task-1"); task.Lifecycle != Running || !task.TurnInFlight {
		t.Fatalf("%+v", task)
	}
}

func TestLaunchWritesNoLifecycle(t *testing.T) {
	for _, from := range lifecycles {
		marked := ok(t)(at(t, from).Open("task-1", 1))
		before := ok(t)(marked.Observe("task-1", ActivityUnknown))
		want, _ := before.Task("task-1")
		next := ok(t)(before.Launch("task-1", 1))
		if task, _ := next.Task("task-1"); task.Lifecycle != want.Lifecycle || !task.TurnInFlight || next.Revision() != before.Revision()+1 {
			t.Errorf("%s: %+v at %d", from, task, next.Revision())
		}
	}
}

// An idle page says nothing of a turn that has not ended: its prompt may have
// been sent, so completed would be read after a crash as done.
func TestAnIdlePageEndsNoOpenTurn(t *testing.T) {
	admitted := ok(t)(running(t).Open("t", 1))
	flying := ok(t)(admitted.Launch("t", 1))
	for _, open := range []Registry{admitted, flying} {
		idle := ok(t)(open.Observe("t", ActivityIdle))
		if idle.Revision() != open.Revision() {
			t.Fatal(idle.Revision())
		}
		is(t, idle, Running)
	}
	// The crash after it: what was stored is read as unknown.
	stored := ok(t)(ok(t)(admitted.Observe("t", ActivityIdle)).Launch("t", 1)).Stored()
	is(t, ok(t)(Registry{}.Restore(stored)), Unknown)
	// A turn that ended leaves the page's rule as it was.
	ended := ok(t)(flying.Settle("t", 1, TurnCompleted))
	is(t, ok(t)(ok(t)(ended.Observe("t", ActivityRunning)).Observe("t", ActivityIdle)), Completed)
	stopped := ok(t)(flying.FinishCancel(cancel(t, flying, 1), 1, CancelConfirmed))
	is(t, ok(t)(ok(t)(stopped.Observe("t", ActivityRunning)).Observe("t", ActivityIdle)), Completed)
	// So does a task with no turn of Farol's.
	is(t, ok(t)(running(t).Observe("t", ActivityIdle)), Completed)
}

// A flight starts only from an open mark: not from nothing, not from an epoch
// only a Cancel or an end recorded, and not after the turn ended.
func TestOnlyAnOpenTurnIsLaunched(t *testing.T) {
	r := running(t)
	refused(t, r, ErrStale)(r.Launch("t", 1))
	opened := ok(t)(r.Open("t", 1))
	refused(t, opened, ErrStale)(opened.Launch("t", 2))
	flying := ok(t)(opened.Launch("t", 1))
	// Said again, it changes nothing.
	if again := ok(t)(flying.Launch("t", 1)); again.Revision() != flying.Revision() {
		t.Fatal(again.Revision())
	}
	for _, from := range []Registry{opened, flying} {
		ended := ok(t)(from.Settle("t", 1, TurnCompleted))
		refused(t, ended, ErrStale)(ended.Launch("t", 1))
		// A repeated mark does not reopen it.
		marked := ok(t)(ended.Open("t", 1))
		refused(t, marked, ErrStale)(marked.Launch("t", 1))
		flight(t, marked, false)
	}
	for _, result := range []CancelResult{CancelConfirmed, CancelUnknown} {
		// A Cancel between the mark and the flight leaves the turn open.
		cancelled := ok(t)(opened.FinishCancel(cancel(t, opened, 1), 1, result))
		flight(t, ok(t)(cancelled.Launch("t", 1)), true)
		// One at an epoch nobody marked does not open it.
		unmarked := ok(t)(r.FinishCancel(cancel(t, r, 1), 1, result))
		refused(t, unmarked, ErrStale)(unmarked.Launch("t", 1))
	}
}

func TestATurnIsInFlightFromItsBeginningUntilItsEnd(t *testing.T) {
	r := began(t, running(t), "t", 1)
	flight(t, r, true)
	r = ok(t)(r.Settle("t", 1, TurnCompleted))
	flight(t, r, false)

	// A cancelled turn leaves flight when it settles, though that writes
	// nothing.
	r = began(t, r, "t", 2)
	r = ok(t)(r.FinishCancel(cancel(t, r, 2), 2, CancelConfirmed))
	flight(t, r, true)
	r = ok(t)(r.Settle("t", 2, TurnUnknown))
	flight(t, r, false)
	is(t, r, Cancelled)

	r = began(t, r, "t", 3)
	r = ok(t)(r.FinishCancel(cancel(t, r, 3), 3, CancelUnknown))
	flight(t, r, true)
	flight(t, ok(t)(r.Settle("t", 3, TurnCompleted)), false)
}

// The mark is published, never stored, and each change of it or of the
// lifecycle is one revision step.
func TestTheFlightMarkAndItsRevisionSteps(t *testing.T) {
	r := admit(t, Registry{}, 1)
	refused(t, r, ErrMissing)(r.Open("missing", 1))
	refused(t, r, ErrMissing)(r.Launch("missing", 1))
	refused(t, r, ErrMissing)(r.Settle("missing", 1, TurnCompleted))
	// Ending what was never begun leaves an idle task as it is.
	if next := ok(t)(r.Settle("task-1", 0, TurnCompleted)); next.Revision() != 1 {
		t.Fatal(next.Revision())
	}
	r = ok(t)(r.Open("task-1", 1))
	if task, _ := r.Task("task-1"); r.Revision() != 2 || task.TurnInFlight || task.Lifecycle != Running {
		t.Fatalf("%d %+v", r.Revision(), task)
	}
	r = ok(t)(r.Launch("task-1", 1))
	if r.Revision() != 3 {
		t.Fatalf("idle to running in flight took %d", r.Revision()-1)
	}
	if again := began(t, r, "task-1", 1); again.Revision() != 3 {
		t.Fatal(again.Revision())
	}
	r = ok(t)(r.Observe("task-1", ActivityUnknown))
	if task, _ := r.Task("task-1"); !task.TurnInFlight {
		t.Fatal("another change dropped the mark")
	}
	stored := r.Stored()
	restarted := ok(t)(Registry{}.Restore(stored))
	if task, _ := restarted.Task("task-1"); task.TurnInFlight || restarted.Revision() != stored.Revision {
		t.Fatalf("%+v", task)
	}
	r = ok(t)(r.Settle("task-1", 1, TurnUnknown))
	if task, _ := r.Task("task-1"); task.TurnInFlight || r.Revision() != 5 {
		t.Fatalf("%d %+v", r.Revision(), task)
	}
}

func TestAClosedTaskTakesNoCancel(t *testing.T) {
	r := began(t, running(t), "t", 1)
	old := cancel(t, r, 1)
	r = ok(t)(r.Close("t"))
	refused(t, r, ErrMissing)(r.FinishCancel(old, 1, CancelConfirmed))
	if _, err := r.ticket("t", 1); err != ErrMissing {
		t.Fatal(err)
	}
	// The same thread admitted again has a route that counts from the start: the
	// old ticket's epoch comes back, for another admission.
	r = ok(t)(r.AdmitThread("t", "turn-again"))
	r = began(t, r, "t", 1)
	refused(t, r, ErrStale)(r.FinishCancel(old, 1, CancelConfirmed))
	refused(t, r, ErrStale)(r.FinishCancel(old, 1, CancelUnknown))
}

func TestAnEpochOlderThanTheTurnsIsRefused(t *testing.T) {
	r := began(t, running(t), "t", 1)
	old := cancel(t, r, 1)
	// Both transitions refuse it, after the mark of a newer turn and after its
	// flight.
	opened := ok(t)(r.Open("t", 2))
	refused(t, opened, ErrStale)(opened.Open("t", 1))
	refused(t, opened, ErrStale)(opened.Launch("t", 1))
	r = ok(t)(opened.Launch("t", 2))
	refused(t, r, ErrStale)(r.Open("t", 1))
	refused(t, r, ErrStale)(r.Launch("t", 1))
	refused(t, r, ErrStale)(r.Settle("t", 1, TurnCompleted))
	refused(t, r, ErrStale)(r.Settle("t", 0, TurnCompleted))
	// A page epoch read before the last admission does not revive its ticket.
	refused(t, r, ErrStale)(r.FinishCancel(old, 1, CancelConfirmed))
	refused(t, r, ErrStale)(r.FinishCancel(old, 1, CancelUnknown))
	if _, err := r.StartCancel("t", 1); err != ErrStale {
		t.Fatal(err)
	}
}

func TestOnlyRunningWorkIsCancelled(t *testing.T) {
	r := admit(t, Registry{}, 1)
	want := func(r Registry, epoch uint64, expected error) {
		t.Helper()
		if _, err := r.StartCancel("task-1", epoch); err != expected {
			t.Fatalf("%v, want %v", err, expected)
		}
	}
	want(r, 0, ErrIdle)
	want(ok(t)(r.Window("task-1", false)), 0, ErrIdle)
	want(ok(t)(r.Observe("task-1", ActivityUnknown)), 0, ErrIdle)
	r = began(t, r, "task-1", 1)
	want(r, 1, nil)
	confirmed := ok(t)(r.FinishCancel(Ticket{TaskID: "task-1", TurnID: "turn-1", Epoch: 1, InFlight: true}, 1, CancelConfirmed))
	want(confirmed, 1, ErrIdle)
	// Left unknown with its turn in flight, it may be asked again; not once the
	// turn ended.
	unknown := ok(t)(r.Observe("task-1", ActivityUnknown))
	want(unknown, 1, nil)
	want(ok(t)(unknown.Settle("task-1", 1, TurnUnknown)), 1, ErrIdle)
	// An Agent that owes a result is cancelled by its own path.
	for _, agent := range []AgentSummary{summary(AgentRunning, DeliveryNone), summary(AgentCompleted, DeliveryPending)} {
		want(ok(t)(r.SetAgent("task-1", agent)), 1, ErrBusy)
	}
	want(ok(t)(r.SetAgent("task-1", summary(AgentCompleted, DeliveryAcknowledged))), 1, nil)
	if _, err := r.StartCancel("missing", 1); err != ErrMissing {
		t.Fatal(err)
	}
}

func TestRefusesATurnValueItDoesNotKnow(t *testing.T) {
	r := began(t, running(t), "t", 1)
	open := cancel(t, r, 1)
	refused(t, r, ErrValue)(r.Open("t", 0))
	refused(t, r, ErrValue)(r.Launch("t", 0))
	refused(t, r, ErrValue)(r.Settle("t", 1, "idle"))
	refused(t, r, ErrValue)(r.FinishCancel(open, 1, "not_running"))
}
