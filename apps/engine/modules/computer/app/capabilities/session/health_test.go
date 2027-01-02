package session

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

// healthQuery is what one Health names.
type healthQuery struct {
	Binding            identity.Binding
	ExpectedInstanceID string
	Snapshot           *connection.Sample
}

func (h *harness) health(q healthQuery) (*HealthResult, error) {
	return h.healthAt(context.Background(), q)
}

func (h *harness) healthAt(ctx context.Context, q healthQuery) (*HealthResult, error) {
	return h.service.Health(ctx, q.Binding, q.ExpectedInstanceID, q.Snapshot)
}

func (h *harness) namedHealth() healthQuery {
	return healthQuery{
		Binding:            h.binding,
		ExpectedInstanceID: "instance",
		Snapshot: &connection.Sample{
			RuntimeInstanceID: "instance",
			SnapshotAtMillis:  5,
		},
	}
}

// The current slot answers through its own attachment, under the admission,
// with exactly the query's expected instance and snapshot, and the result is
// the observation's. Nothing is written.
func TestHealthReadsTheCurrentSlotThroughItsOwnerUnderTheAdmission(t *testing.T) {
	h := newHarness(t)
	h.open("current")
	h.calls.take()
	before := h.state()
	q := h.namedHealth()
	got, err := h.health(q)
	if err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "observe health current*")
	want := &HealthResult{
		State:                      "recent_transport",
		Reason:                     "recent_poll_success",
		LocalReady:                 true,
		ObservedAtMillis:           millis(10),
		ValidUntilMillis:           millis(20),
		LastPollSuccessMillis:      millis(30),
		LastResponseAcceptedMillis: millis(40),
		NextRetryMillis:            millis(50),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result %+v; want %+v", got, want)
	}
	if h.observer.healthQuery.ExpectedInstanceID != "instance" || h.observer.healthQuery.Snapshot != q.Snapshot {
		t.Fatal("the observation was not asked the query", h.observer.healthQuery)
	}
	h.requireAdmissionFree()
	if after := h.state(); !reflect.DeepEqual(before, after) {
		t.Fatalf("a health read changed state: %+v -> %+v", before, after)
	}
	// An unobserved snapshot is passed on as absent.
	q.Snapshot = nil
	if _, err := h.health(q); err != nil || h.observer.healthQuery.Snapshot != nil {
		t.Fatal("a missing snapshot was invented", err)
	}
}

// The owner's own refusal is the operation's refusal, unchanged and not the
// Service's.
func TestHealthReturnsTheOwnersRefusalUnchanged(t *testing.T) {
	h := newHarness(t)
	h.open("current")
	h.observer.healthErr = errors.New("owner refused")
	if _, err := h.health(h.namedHealth()); !errors.Is(err, h.observer.healthErr) || errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal(err)
	}
	h.requireAdmissionFree()
}

// Only a slot that is current, started, not closing and named by exactly its
// own binding answers; every other request is the Service's refusal and no
// owner is asked. This includes a closed slot: its health is never current.
func TestHealthRefusesEverySlotThatIsNotCurrentStartedAndNamed(t *testing.T) {
	foreign := func(change func(*identity.Binding)) func(*harness, *healthQuery) {
		return func(_ *harness, q *healthQuery) { change(&q.Binding) }
	}
	for name, arrange := range map[string]func(*harness, *healthQuery){
		"no slot":            func(h *harness, _ *healthQuery) { h.service.current = nil },
		"closing":            func(h *harness, _ *healthQuery) { h.service.current.closing = true },
		"startup uncertain":  func(h *harness, _ *healthQuery) { h.service.current.startupUncertain = true },
		"foreign build":      foreign(func(b *identity.Binding) { b.BuildID = "foreign" }),
		"foreign profile":    foreign(func(b *identity.Binding) { b.ProfileID = "foreign" }),
		"foreign backend":    foreign(func(b *identity.Binding) { b.BackendGeneration = "foreign" }),
		"foreign runtime":    foreign(func(b *identity.Binding) { b.RuntimeID = "foreign" }),
		"foreign generation": foreign(func(b *identity.Binding) { b.ConnectorGeneration = "1" }),
		"closed by ordinary close": func(h *harness, _ *healthQuery) {
			if _, err := h.close("close", nil); err != nil {
				h.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.open("current")
			q := h.namedHealth()
			arrange(h, &q)
			h.calls.take()
			if _, err := h.health(q); !refusal.Is(err, workspace.Unavailable()) {
				t.Fatal("answered", err)
			}
			for _, call := range h.calls.take() {
				if call == "observe health current" || call == "observe health current*" || call == "observe stopped current*" {
					t.Fatal("the owner was asked", call)
				}
			}
			h.requireAdmissionFree()
		})
	}
}

// A refused context takes nothing: no admission, no owner.
func TestHealthRefusesNilEndedAndCancelledWaitersWithTheServiceRefusal(t *testing.T) {
	h := newHarness(t)
	h.open("current")
	h.calls.take()
	enters0, leaves0 := h.admission.Counts()
	if _, err := h.healthAt(nil, h.namedHealth()); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("nil context", err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.healthAt(ended, h.namedHealth()); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("ended context", err)
	}
	h.admission.Hold()
	waiting, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { _, err := h.healthAt(waiting, h.namedHealth()); done <- err }()
	bound, release := context.WithTimeout(context.Background(), wait)
	defer release()
	if err := h.admission.AwaitWaiting(bound, 1); err != nil {
		t.Fatal("health did not wait for the held admission", err)
	}
	if len(h.calls.take()) != 0 {
		t.Fatal("health acted while waiting")
	}
	stop()
	if err := <-done; !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("cancelled waiter", err)
	}
	h.admission.Release()
	if enters, leaves := h.admission.Counts(); enters != enters0 || leaves != leaves0 || len(h.calls.take()) != 0 {
		t.Fatal("a refused waiter took the admission or asked the owner")
	}
}

// NF-1512-SCOPE: after Close and Open the new slot is current; a request that
// names the old slot is refused although the instance and snapshot match what
// a current read carries. The old slot's owner-stopped origin does not answer
// for it either.
func TestHealthRefusesTheOldSlotAfterCloseAndOpen(t *testing.T) {
	for _, ownerStop := range []bool{false, true} {
		name := "ordinary close"
		if ownerStop {
			name = "owner stop close"
		}
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			if _, err := h.openWith(h.openCommand("first")); err != nil {
				t.Fatal(err)
			}
			old := h.namedHealth()
			if _, err := h.health(old); err != nil {
				t.Fatal(err)
			}
			if _, err := h.close("close", func(c *connector.CloseCommand) { c.Ordinary, c.OwnerStop = !ownerStop, ownerStop }); err != nil {
				t.Fatal(err)
			}
			next := h.openCommand("second")
			next.RuntimeID = "next-runtime"
			opened, err := h.openWith(next)
			if err != nil {
				t.Fatal(err)
			}
			if opened.Opened.Endpoint.Binding == h.binding {
				t.Fatal("the second slot kept the first binding")
			}
			h.calls.take()
			before := h.state()
			if _, err := h.health(old); !refusal.Is(err, workspace.Unavailable()) {
				t.Fatal("the old slot was answered", err)
			}
			if len(h.calls.take()) != 0 || !reflect.DeepEqual(before, h.state()) {
				t.Fatal("the stale read asked the owner or changed state")
			}
			current := h.namedHealth()
			current.Binding = opened.Opened.Endpoint.Binding
			if _, err := h.health(current); err != nil {
				t.Fatal("the current slot is refused", err)
			}
		})
	}
}

func (h *harness) ownerStopped() {
	h.t.Helper()
	h.open("stopped")
	if _, err := h.close("stop", func(c *connector.CloseCommand) { c.Ordinary, c.OwnerStop = false, true }); err != nil {
		h.t.Fatal(err)
	}
	if closed := h.service.closed; closed == nil || !closed.ownerStopped || !closed.retired {
		h.t.Fatal("the stop was not acknowledged", closed)
	}
	h.calls.take()
}

func (h *harness) stoppedQuery() healthQuery {
	return healthQuery{
		Binding:            h.binding,
		ExpectedInstanceID: h.binding.RuntimeID,
	}
}

// The stopped answer is the original retired owner's, reached through the
// closed attachment between a recovery check before and one after its
// observation, all under the admission; it carries no readiness.
func TestHealthAnswersAnOwnerStoppedOriginBetweenTwoRecoveryChecks(t *testing.T) {
	h := newHarness(t)
	h.ownerStopped()
	h.ports.ledger.onDisposition = func() {
		if enters, leaves := h.admission.Counts(); enters > leaves {
			h.calls.add("disposition held")
		}
	}
	before := h.state()
	got, err := h.health(h.stoppedQuery())
	if err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "approval 1", "disposition stopped", "disposition held", "observe stopped stopped*", "approval 1", "disposition stopped", "disposition held")
	want := &HealthResult{
		State:            "stopped",
		Reason:           "owner_stopped",
		ObservedAtMillis: millis(10),
		ValidUntilMillis: millis(20),
	}
	if !reflect.DeepEqual(got, want) || h.observer.stoppedInstance != h.binding.RuntimeID {
		t.Fatalf("result %+v asked for %q", got, h.observer.stoppedInstance)
	}
	h.requireAdmissionFree()
	if after := h.state(); !reflect.DeepEqual(before, after) {
		t.Fatalf("the stopped read changed state: %+v -> %+v", before, after)
	}
}

// Every missing precondition of the stopped answer refuses with the Service's
// refusal before the owner is asked; a recovery that is not settled is
// refused after exactly one check.
func TestHealthRefusesAnOriginThatCannotAnswerStopped(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(*harness, *healthQuery)
		checks  int
	}{
		"no closed origin":           {func(h *harness, _ *healthQuery) { h.service.closed = nil }, 0},
		"consumed":                   {func(h *harness, _ *healthQuery) { h.service.closed.consumed = true }, 0},
		"not owner stopped":          {func(h *harness, _ *healthQuery) { h.service.closed.ownerStopped = false }, 0},
		"not retired":                {func(h *harness, _ *healthQuery) { h.service.closed.retired = false }, 0},
		"snapshot present":           {func(h *harness, q *healthQuery) { q.Snapshot = &connection.Sample{} }, 0},
		"foreign binding":            {func(h *harness, q *healthQuery) { q.Binding.BackendGeneration = "foreign" }, 0},
		"foreign instance":           {func(h *harness, q *healthQuery) { q.ExpectedInstanceID = "foreign" }, 0},
		"recovery pending":           {func(h *harness, _ *healthQuery) { h.ports.ledger.disposition = "pending_operation" }, 1},
		"recovery unknown":           {func(h *harness, _ *healthQuery) { h.ports.ledger.disposition = "operation_unknown" }, 1},
		"recovery authority unknown": {func(h *harness, _ *healthQuery) { h.ports.approvalErr = workspace.Unavailable() }, 0},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.ownerStopped()
			q := h.stoppedQuery()
			test.arrange(h, &q)
			if _, err := h.health(q); !refusal.Is(err, workspace.Unavailable()) {
				t.Fatal("answered", err)
			}
			log := h.calls.take()
			if countOf(log, "disposition stopped") != test.checks || countOf(log, "observe stopped stopped*") != 0 {
				t.Fatal(log)
			}
			h.requireAdmissionFree()
		})
	}
}

// An origin that stops being answerable while the owner observes is refused
// after the observation, and an observation that fails is reported as it is
// without the second check. The rechecked conditions are the context, the
// kept origin, the absence of a current slot and the recovery.
func TestHealthRechecksTheOriginAfterTheOwnerObserved(t *testing.T) {
	for name, test := range map[string]struct {
		during func(*harness, context.CancelFunc)
		err    error
		checks int
	}{
		"context ended":    {func(_ *harness, cancel context.CancelFunc) { cancel() }, workspace.Unavailable(), 1},
		"origin forgotten": {func(h *harness, _ context.CancelFunc) { h.service.closed = nil }, workspace.Unavailable(), 1},
		"origin replaced": {func(h *harness, _ context.CancelFunc) {
			h.service.closed = &closedSlot[parts]{sequence: h.service.closed.sequence + 1}
		}, workspace.Unavailable(), 1},
		"slot current":       {func(h *harness, _ context.CancelFunc) { h.service.current = &Slot[parts]{} }, workspace.Unavailable(), 1},
		"recovery pending":   {func(h *harness, _ context.CancelFunc) { h.ports.ledger.disposition = "pending_operation" }, workspace.Unavailable(), 2},
		"recovery unknown":   {func(h *harness, _ context.CancelFunc) { h.ports.ledger.disposition = "operation_unknown" }, workspace.Unavailable(), 2},
		"settled throughout": {func(*harness, context.CancelFunc) {}, nil, 2},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.ownerStopped()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			h.observer.onStopped = func() { test.during(h, cancel) }
			_, err := h.healthAt(ctx, h.stoppedQuery())
			if test.err == nil && err != nil || test.err != nil && !refusal.Is(err, test.err) {
				t.Fatal(err)
			}
			if got := countOf(h.calls.take(), "disposition stopped"); got != test.checks {
				t.Fatal("recovery checks", got)
			}
			h.requireAdmissionFree()
		})
	}
	t.Run("owner refusal", func(t *testing.T) {
		h := newHarness(t)
		h.ownerStopped()
		h.observer.stoppedErr = errors.New("owner refused")
		if _, err := h.health(h.stoppedQuery()); !errors.Is(err, h.observer.stoppedErr) || errors.As(err, new(*domain.WorkspaceFailure)) {
			t.Fatal(err)
		}
		if got := countOf(h.calls.take(), "disposition stopped"); got != 1 {
			t.Fatal("recovery rechecked after a refused observation", got)
		}
	})
}

// A new Open retires the owner stop presentation, even one refused before
// publication, so a closed origin never answers after it.
func TestHealthDoesNotAnswerAStoppedOriginAfterAnOpenAttempt(t *testing.T) {
	h := newHarness(t)
	h.ownerStopped()
	h.root.claimErr = workspace.Unavailable()
	if _, err := h.openWith(h.openCommand("refused")); err == nil {
		t.Fatal("the refused Open succeeded")
	}
	h.calls.take()
	if _, err := h.health(h.stoppedQuery()); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("answered", err)
	}
	if countOf(h.calls.take(), "observe stopped stopped*") != 0 {
		t.Fatal("the owner was asked")
	}
}

// Observations wait for the one admission and release it.
func TestHealthAndPollingWaitForTheOneAdmission(t *testing.T) {
	h := newHarness(t)
	h.open("current")
	h.calls.take()
	enters0, _ := h.admission.Counts()
	operations := map[string]func() error{
		"health":  func() error { _, err := h.health(h.namedHealth()); return err },
		"polling": func() error { _, err := h.polling(h.namedPolling()); return err },
	}
	for _, name := range []string{"health", "polling"} {
		h.admission.Hold()
		done := make(chan error, 1)
		go func() { done <- operations[name]() }()
		bound, cancel := context.WithTimeout(context.Background(), wait)
		if err := h.admission.AwaitWaiting(bound, 1); err != nil {
			cancel()
			h.admission.Release()
			t.Fatalf("%s did not wait for the held admission: %v", name, err)
		}
		cancel()
		if got := h.calls.take(); len(got) != 0 {
			t.Fatalf("%s acted while waiting: %v", name, got)
		}
		h.admission.Release()
		if err := <-done; err != nil {
			t.Fatal(name, err)
		}
		h.calls.take()
	}
	if enters, leaves := h.admission.Counts(); enters != leaves || enters != enters0+2 {
		t.Fatal("admission not released exactly once per entry", enters, leaves)
	}
}
