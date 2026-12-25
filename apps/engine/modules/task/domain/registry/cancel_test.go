package registry

import "testing"

func cancel(t *testing.T, r Registry) Ticket {
	t.Helper()
	found, err := r.StartCancel("task-1")
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func is(t *testing.T, r Registry, want Lifecycle) {
	t.Helper()
	if task, _ := r.Task("task-1"); task.Lifecycle != want {
		t.Fatalf("lifecycle %q, want %q", task.Lifecycle, want)
	}
}

func TestACancelWritesWhatThePageAnswered(t *testing.T) {
	r := at(t, Running)
	given := cancel(t, r)
	if given != (Ticket{TaskID: "task-1", TurnID: "turn-1"}) {
		t.Fatalf("%+v", given)
	}
	cancelled := ok(t)(r.FinishCancel(given, CancelConfirmed))
	is(t, cancelled, Cancelled)
	is(t, ok(t)(cancelled.FinishCancel(given, CancelUnknown)), Unknown)
	is(t, ok(t)(r.FinishCancel(given, CancelUnknown)), Unknown)
}

// Its click may have run, so an idle page does not say how the work ended.
func TestAnUnknownCancelStaysUnknownOverAnIdlePage(t *testing.T) {
	r := at(t, Running)
	r = ok(t)(r.FinishCancel(cancel(t, r), CancelUnknown))
	is(t, ok(t)(r.Observe("task-1", ActivityIdle)), Unknown)
}

func TestACancelOfAnotherAdmissionWritesNothing(t *testing.T) {
	r := at(t, Running)
	old := cancel(t, r)
	closed := ok(t)(r.Close("task-1"))
	refused(t, closed, ErrMissing)(closed.FinishCancel(old, CancelConfirmed))
	again := ok(t)(ok(t)(closed.AdmitOwner("task-1", "session-1", "turn-again")).Observe("task-1", ActivityRunning))
	refused(t, again, ErrStale)(again.FinishCancel(old, CancelConfirmed))
	refused(t, again, ErrStale)(again.FinishCancel(old, CancelUnknown))
}

func TestOnlyRunningWorkIsCancelled(t *testing.T) {
	want := func(r Registry, expected error) {
		t.Helper()
		if _, err := r.StartCancel("task-1"); err != expected {
			t.Fatalf("%v, want %v", err, expected)
		}
	}
	for _, lifecycle := range lifecycles {
		if lifecycle != Running {
			want(at(t, lifecycle), ErrIdle)
		}
	}
	r := at(t, Running)
	want(r, nil)
	// An Agent that owes a result is cancelled by its own path.
	for _, agent := range []AgentSummary{summary(AgentRunning, DeliveryNone), summary(AgentCompleted, DeliveryPending)} {
		want(ok(t)(r.SetAgent("task-1", agent)), ErrBusy)
	}
	want(ok(t)(r.SetAgent("task-1", summary(AgentCompleted, DeliveryAcknowledged))), nil)
	if _, err := r.StartCancel("missing"); err != ErrMissing {
		t.Fatal(err)
	}
}

func TestRefusesACancelResultItDoesNotKnow(t *testing.T) {
	r := at(t, Running)
	refused(t, r, ErrValue)(r.FinishCancel(cancel(t, r), "not_running"))
}
