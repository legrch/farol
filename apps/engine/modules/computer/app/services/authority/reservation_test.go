package authority

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/host"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

// free is a connector whose slot is free and a journal with nothing pending.
type free struct {
	capability.AuthorityStarts
	capability.AuthoritySlot
	capability.OriginalStops
	capability.Admissions
}

func (free) Claim() (func(), bool) { return func() {}, true }

func (free) State() connector.Process { return connector.Process{} }

func (free) Facts() host.Facts { return host.Facts{} }

func (free) Status(context.Context) (journal.StopLedger, error) { return journal.StopLedger{}, nil }

func TestTheKeyChangeAsksTheOwnerOfTheAuthority(t *testing.T) {
	ctx := context.Background()
	asked := Reservation{Authority: New(Dependencies{Starts: free{}, Slot: free{}, Stops: free{}, Desktop: free{}})}
	release, answer := asked.ReserveKeyChange(ctx)
	if release == nil || answer.Status != connector.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	if second, refused := asked.ReserveKeyChange(ctx); second != nil ||
		refused.Status != connector.RecordRefused || refused.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("two key changes", refused.Status, refused.Code)
	}
	if _, held := asked.HoldChange(ctx); held {
		t.Fatal("a change beside the key change")
	}
	release()
	free, held := asked.HoldChange(ctx)
	if !held {
		t.Fatal("the released reservation was refused")
	}
	if beside, _ := asked.ReserveKeyChange(ctx); beside != nil {
		t.Fatal("a key change beside a change")
	}
	if beside, refused := asked.HoldPublication(ctx); beside != nil || refused != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("a publication beside a change", refused)
	}
	free()
	published, refused := asked.HoldPublication(ctx)
	if published == nil || refused != "" {
		t.Fatal("the released reservation was refused", refused)
	}
	if _, held := asked.HoldChange(ctx); held {
		t.Fatal("a change beside a publication")
	}
	published()
	if again, _ := asked.ReserveKeyChange(ctx); again == nil {
		t.Fatal("the released reservation was refused")
	}
	// Without its owner nothing is reserved.
	if none, refused := (Reservation{}).ReserveKeyChange(ctx); none != nil || refused.Status != connector.RecordRefused {
		t.Fatal(refused)
	}
	if _, held := (Reservation{}).HoldChange(ctx); held {
		t.Fatal("held without an owner")
	}
	if none, held := (Reservation{}).HoldStart(ctx); held || none != nil || !(Reservation{}).Held(ctx) {
		t.Fatal("a start was let in without an owner")
	}
	if (Reservation{}).Stands(ctx) {
		t.Fatal("a hold was proved without an owner")
	}
	if none, refused := (Reservation{}).HoldPublication(ctx); none != nil || refused != "AUTHORITY_CHANGE_IN_PROGRESS" {
		t.Fatal("published without an owner", refused)
	}
}

func TestOneHolderAtATimeAndASecondIsRefusedAtOnce(t *testing.T) {
	s, _ := open(t)
	hold := Reservation{Authority: s}.hold
	start, _ := hold(connectorStart)
	if start == nil {
		t.Fatal("a free reservation was refused")
	}
	// Nothing waits: this returns while the first still holds.
	if release, second := hold(authorityChange); release != nil || second.HeldBy != connectorStart {
		t.Fatal("two holders", second.HeldBy)
	}
	start()
	change, _ := hold(authorityChange)
	if change == nil {
		t.Fatal("a released reservation was refused")
	}
	// A release of the earlier hold releases nothing of the later one.
	start()
	if release, third := hold(connectorStart); release != nil || third.HeldBy != authorityChange {
		t.Fatal("a stale release freed the reservation", third.HeldBy)
	}
}

func TestAHoldNeedsAKnownHolder(t *testing.T) {
	s, _ := open(t)
	hold := Reservation{Authority: s}.hold
	for _, holder := range []Holder{"", "someone", "agent-admission"} {
		got, _ := hold(holder)
		if got != nil {
			t.Fatal("held for", holder)
		}
	}
	for _, holder := range []Holder{authorityChange, connectorStart} {
		got, _ := hold(holder)
		if got == nil {
			t.Fatal("refused for", holder)
		}
		got()
	}
}

func TestAStartHoldsTheOneReservation(t *testing.T) {
	ctx := context.Background()
	owner := New(Dependencies{})
	reservation := Reservation{Authority: owner}
	if reservation.Held(ctx) || reservation.Stands(ctx) {
		t.Fatal("a fresh owner holds nothing")
	}
	release, ok := reservation.HoldStart(ctx)
	if !ok || !reservation.Held(ctx) || !reservation.Stands(ctx) {
		t.Fatal("a start did not take a free reservation")
	}
	free, other := reservation.hold(authorityChange)
	if free != nil || other.HeldBy != connectorStart {
		t.Fatal(other)
	}
	if again, ok := reservation.HoldStart(ctx); ok || again != nil {
		t.Fatal("it was given twice")
	}
	release()
	if reservation.Held(ctx) || reservation.Stands(ctx) {
		t.Fatal("the released reservation is still held")
	}
	// Held by another, a start is refused, and its old release frees nothing.
	change, _ := reservation.hold(authorityChange)
	if change == nil {
		t.Fatal("change refused")
	}
	if again, ok := reservation.HoldStart(ctx); ok || again != nil {
		t.Fatal("a second holder was let in")
	}
	release()
	if !reservation.Held(ctx) {
		t.Fatal("a stale release freed another's hold")
	}
}

func TestTheKeyChangeHoldsTheAuthorityAndTheSlot(t *testing.T) {
	s, w := open(t)
	ctx := context.Background()
	release, reserved := (Reservation{Authority: s}).ReserveKeyChange(ctx)
	if reserved.Status != Done || release == nil || !w.claimed {
		t.Fatal(reserved)
	}
	if other := change(t, s, w, rename); other.Status != Refused || other.Code != codeTransition || other.HeldBy != authorityChange {
		t.Fatal("a change beside the key change", other.Status, other.Code)
	}
	if release, again := (Reservation{Authority: s}).ReserveKeyChange(ctx); release != nil || again.Code != codeTransition {
		t.Fatal("two key changes", again.Code)
	}
	release()
	if w.claimed {
		t.Fatal("the slot is kept")
	}
	// Also where the journal can no longer be read.
	for _, unread := range []bool{false, true} {
		w.pending, w.failures["status"] = true, unread
		if release, refused := (Reservation{Authority: s}).ReserveKeyChange(ctx); release != nil || refused.Code != codeStopUnfinished || w.claimed {
			t.Fatal("over an unfinished stop", refused.Code)
		}
	}
	w.pending = false
	if release, refused := (Reservation{Authority: s}).ReserveKeyChange(ctx); release != nil || refused.Code != codeTransition || w.claimed {
		t.Fatal("over a journal that cannot be read", refused.Code)
	}
	w.failures["status"] = false
	w.busy = true
	if release, refused := (Reservation{Authority: s}).ReserveKeyChange(ctx); release != nil || refused.Code != codeRunning {
		t.Fatal("beside a connector task", refused.Code)
	}
	w.busy = false
	if release, free := (Reservation{Authority: s}).ReserveKeyChange(ctx); release == nil {
		t.Fatal("a refused key change kept the authority", free.Code)
	}
}

// A panic of a port leaves neither the authority nor the slot held, on the way
// to the reservation, at its release, and where the release of the slot panics.
func TestAPanicFreesTheReservation(t *testing.T) {
	panics := func(run func()) {
		defer func() {
			if recover() == nil {
				t.Error("no panic")
			}
		}()
		run()
	}
	for _, point := range []string{"status", "read", "freed"} {
		s, w := open(t)
		w.on[point] = func() { panic(point) }
		panics(func() {
			release, _ := (Reservation{Authority: s}).ReserveKeyChange(context.Background())
			release()
		})
		if point == "read" {
			panics(func() { _, _ = (Reservation{Authority: s}).HoldPublication(context.Background()) })
		}
		if held, _ := (Reservation{Authority: s}).hold(connectorStart); held == nil {
			t.Error(point, "the authority is kept")
		}
		if point != "freed" && w.claimed {
			t.Error(point, "the slot is kept")
		}
	}
}

// A publication and a start of the connector exclude each other whichever comes
// first, and none is made over a connector that runs.
func TestAPublicationIsRefusedWhileAConnectorStartsOrRuns(t *testing.T) {
	ctx := context.Background()
	for name, row := range map[string]struct {
		given func(*world, *Service)
		code  string
	}{
		"running":  {func(w *world, _ *Service) { w.running = true }, "CONNECTOR_STOP_REQUIRED"},
		"starting": {func(w *world, _ *Service) { w.starting = true }, "CONNECTOR_STOP_REQUIRED"},
		"a start that holds the authority": {func(_ *world, s *Service) {
			_, _ = (Reservation{Authority: s}).hold(connectorStart)
		}, "CONNECTOR_STOP_REQUIRED"},
		// The owner's Connect starts under the hold of its key change.
		"a start under a key change": {func(w *world, s *Service) {
			_, _ = (Reservation{Authority: s}).ReserveKeyChange(ctx)
			w.starting = true
		}, "CONNECTOR_STOP_REQUIRED"},
		"a key change": {func(_ *world, s *Service) { _, _ = (Reservation{Authority: s}).ReserveKeyChange(ctx) }, codeTransition},
		"another change": {func(_ *world, s *Service) {
			_, _ = (Reservation{Authority: s}).hold(authorityChange)
		}, codeTransition},
	} {
		s, w := open(t)
		row.given(w, s)
		before := s.taken()
		if release, code := (Reservation{Authority: s}).HoldPublication(ctx); code != row.code || release != nil || s.taken() != before {
			t.Error(name, code, s.taken())
		}
	}

	// A new host publishes before the desktop said what it knows, and beside a
	// check, which holds the slot alone.
	s, w := open(t)
	w.closed, w.checking = true, true
	release, code := (Reservation{Authority: s}).HoldPublication(ctx)
	if code != "" || release == nil {
		t.Fatal(code)
	}
	if start, _ := (Reservation{Authority: s}).hold(connectorStart); start != nil {
		t.Fatal("a start beside a publication")
	}
	release()
	if start, _ := (Reservation{Authority: s}).hold(connectorStart); start == nil {
		t.Fatal("the publication kept the authority")
	}
}
