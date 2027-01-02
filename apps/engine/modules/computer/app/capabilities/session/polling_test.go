package session

import (
	"context"
	"errors"
	"reflect"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/tests/support/refusal"
)

// pollingSample is what one Polling names.
type pollingSample struct {
	Binding           identity.Binding
	Cycles            *uint64
	Errors            *uint64
	LastSuccessMillis *uint64
}

func (h *harness) polling(q pollingSample) (*clientport.ConnectorPolling, error) {
	return h.pollingAt(context.Background(), q)
}

func (h *harness) pollingAt(ctx context.Context, q pollingSample) (*clientport.ConnectorPolling, error) {
	return h.service.Polling(ctx, capabilityport.ConnectionPollingParams{
		Binding:           q.Binding,
		Cycles:            q.Cycles,
		Failures:          q.Errors,
		LastSuccessMillis: q.LastSuccessMillis,
	})
}

func (h *harness) namedPolling() pollingSample {
	return pollingSample{
		Binding:           h.binding,
		Cycles:            millis(4),
		Errors:            millis(5),
		LastSuccessMillis: millis(6),
	}
}

// The current slot answers through its own attachment, under the admission,
// with exactly the query's samples; nothing is written.
func TestPollingReadsTheCurrentSlotThroughItsOwnerUnderTheAdmission(t *testing.T) {
	h := newHarness(t)
	h.open("current")
	h.calls.take()
	before := h.state()
	q := h.namedPolling()
	got, err := h.polling(q)
	if err != nil {
		t.Fatal(err)
	}
	requireCalls(t, h.calls.take(), "observe polling current*")
	want := &clientport.ConnectorPolling{
		State:            "recent",
		ObservedAtMillis: 7,
		Cycles:           millis(1),
		Errors:           millis(2),
		AgeSeconds:       millis(3),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result %+v; want %+v", got, want)
	}
	if h.observer.pollingQuery != (clientport.ConnectorPollingObservation{
		Cycles:            q.Cycles,
		Errors:            q.Errors,
		LastSuccessMillis: q.LastSuccessMillis,
	}) {
		t.Fatal("the observation was not asked the query", h.observer.pollingQuery)
	}
	h.requireAdmissionFree()
	if after := h.state(); !reflect.DeepEqual(before, after) {
		t.Fatalf("a polling read changed state: %+v -> %+v", before, after)
	}
	// Absent samples stay absent.
	if _, err := h.polling(pollingSample{Binding: h.binding}); err != nil || h.observer.pollingQuery != (clientport.ConnectorPollingObservation{}) {
		t.Fatal("a missing sample was invented", err)
	}
}

func TestPollingReturnsTheOwnersRefusalUnchanged(t *testing.T) {
	h := newHarness(t)
	h.open("current")
	h.observer.pollingErr = errors.New("owner refused")
	if _, err := h.polling(h.namedPolling()); !errors.Is(err, h.observer.pollingErr) || errors.As(err, new(*domain.WorkspaceFailure)) {
		t.Fatal(err)
	}
	h.requireAdmissionFree()
}

// Only a slot that is current, started, not closing and named by exactly its
// own binding answers; a closed slot has no polling at all.
func TestPollingRefusesEverySlotThatIsNotCurrentStartedAndNamed(t *testing.T) {
	foreign := func(change func(*identity.Binding)) func(*harness, *pollingSample) {
		return func(_ *harness, q *pollingSample) { change(&q.Binding) }
	}
	for name, arrange := range map[string]func(*harness, *pollingSample){
		"no slot":            func(h *harness, _ *pollingSample) { h.service.current = nil },
		"closing":            func(h *harness, _ *pollingSample) { h.service.current.closing = true },
		"startup uncertain":  func(h *harness, _ *pollingSample) { h.service.current.startupUncertain = true },
		"foreign build":      foreign(func(b *identity.Binding) { b.BuildID = "foreign" }),
		"foreign profile":    foreign(func(b *identity.Binding) { b.ProfileID = "foreign" }),
		"foreign backend":    foreign(func(b *identity.Binding) { b.BackendGeneration = "foreign" }),
		"foreign runtime":    foreign(func(b *identity.Binding) { b.RuntimeID = "foreign" }),
		"foreign generation": foreign(func(b *identity.Binding) { b.ConnectorGeneration = "1" }),
		"closed by ordinary close": func(h *harness, _ *pollingSample) {
			if _, err := h.close("close", nil); err != nil {
				h.t.Fatal(err)
			}
		},
		"closed by owner stop": func(h *harness, _ *pollingSample) {
			if _, err := h.close("close", func(c *connector.CloseCommand) { c.Ordinary, c.OwnerStop = false, true }); err != nil {
				h.t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.open("current")
			q := h.namedPolling()
			arrange(h, &q)
			h.calls.take()
			if _, err := h.polling(q); !refusal.Is(err, workspace.Unavailable()) {
				t.Fatal("answered", err)
			}
			if countOf(h.calls.take(), "observe polling current*") != 0 {
				t.Fatal("the owner was asked")
			}
			h.requireAdmissionFree()
		})
	}
}

func TestPollingRefusesNilAndEndedContextsWithTheServiceRefusal(t *testing.T) {
	h := newHarness(t)
	h.open("current")
	h.calls.take()
	enters0, leaves0 := h.admission.Counts()
	if _, err := h.pollingAt(nil, h.namedPolling()); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("nil context", err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := h.pollingAt(ended, h.namedPolling()); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("ended context", err)
	}
	if enters, leaves := h.admission.Counts(); enters != enters0 || leaves != leaves0 || len(h.calls.take()) != 0 {
		t.Fatal("a refused context took the admission or asked the owner")
	}
}

// NF-1512-SCOPE: after Close and Open the new slot is current; a request that
// names the old slot is refused although its samples match what a current
// read carries.
func TestPollingRefusesTheOldSlotAfterCloseAndOpen(t *testing.T) {
	h := newHarness(t)
	if _, err := h.openWith(h.openCommand("first")); err != nil {
		t.Fatal(err)
	}
	old := h.namedPolling()
	if _, err := h.polling(old); err != nil {
		t.Fatal(err)
	}
	if _, err := h.close("close", nil); err != nil {
		t.Fatal(err)
	}
	next := h.openCommand("second")
	next.RuntimeID = "next-runtime"
	opened, err := h.openWith(next)
	if err != nil {
		t.Fatal(err)
	}
	h.calls.take()
	before := h.state()
	if _, err := h.polling(old); !refusal.Is(err, workspace.Unavailable()) {
		t.Fatal("the old slot was answered", err)
	}
	if len(h.calls.take()) != 0 || !reflect.DeepEqual(before, h.state()) {
		t.Fatal("the stale read asked the owner or changed state")
	}
	current := old
	current.Binding = opened.Opened.Endpoint.Binding
	if _, err := h.polling(current); err != nil {
		t.Fatal("the current slot is refused", err)
	}
}
