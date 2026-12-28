package authority

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	journal "github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
)

func TestOneHolderAtATimeAndASecondIsRefusedAtOnce(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	hold := func(holder Holder) *HoldResult {
		t.Helper()
		result, err := s.Hold(ctx, HoldCommand{Holder: holder})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	start := hold(ConnectorStart)
	if start.Release == nil {
		t.Fatal("a free reservation was refused")
	}
	// Nothing waits: this returns while the first still holds.
	if second := hold(AuthorityChange); second.Release != nil || second.HeldBy != ConnectorStart {
		t.Fatal("two holders", second.HeldBy)
	}
	start.Release()
	change := hold(AuthorityChange)
	if change.Release == nil {
		t.Fatal("a released reservation was refused")
	}
	// A release of the earlier hold releases nothing of the later one.
	start.Release()
	if third := hold(ConnectorStart); third.Release != nil || third.HeldBy != AuthorityChange {
		t.Fatal("a stale release freed the reservation", third.HeldBy)
	}
}

func TestAHoldNeedsAKnownHolder(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	for _, holder := range []Holder{"", "someone", "agent-admission"} {
		got, err := s.Hold(ctx, HoldCommand{Holder: holder})
		if got.Release != nil || err == nil {
			t.Fatal("held for", holder, err)
		}
	}
	for _, holder := range []Holder{AuthorityChange, ConnectorStart} {
		got, err := s.Hold(ctx, HoldCommand{Holder: holder})
		if got.Release == nil || err != nil {
			t.Fatal("refused for", holder, err)
		}
		got.Release()
	}
}

func TestTheReservationIsAskedWithoutBeingTaken(t *testing.T) {
	s, _ := open(t)
	ctx := context.Background()
	taken := func() bool {
		result, err := s.Taken(ctx, TakenQuery{})
		if err != nil {
			t.Fatal(err)
		}
		return result.Taken
	}
	if taken() {
		t.Fatal("a fresh owner holds nothing")
	}
	held, err := s.Hold(ctx, HoldCommand{Holder: ConnectorStart})
	if err != nil || held.Release == nil || !taken() || !taken() {
		t.Fatal("a hold is not seen, or asking freed it", err)
	}
	held.Release()
	if taken() {
		t.Fatal("the released reservation is still seen held")
	}
}

// free is a connector whose slot is free and a journal with nothing pending.
type free struct {
	capability.ExecutionConnector
	capability.OriginalStops
	capability.AuthorityDesktop
}

func (free) Claim() (func(), bool)                              { return func() {}, true }
func (free) Running() bool                                      { return false }
func (free) Starting() bool                                     { return false }
func (free) Closed() bool                                       { return false }
func (free) Status(context.Context) (journal.StopLedger, error) { return journal.StopLedger{}, nil }

func TestTheKeyChangeAsksTheOwnerOfTheAuthority(t *testing.T) {
	ctx := context.Background()
	asked := Reservation{Authority: New(Dependencies{Connector: free{}, Stops: free{}, Desktop: free{}})}
	release, answer := asked.ReserveKeyChange(ctx)
	if release == nil || answer.Status != capability.RecordDone {
		t.Fatal(answer.Status, answer.Code)
	}
	if second, refused := asked.ReserveKeyChange(ctx); second != nil ||
		refused.Status != capability.RecordRefused || refused.Code != "AUTHORITY_CHANGE_IN_PROGRESS" {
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
	if none, refused := (Reservation{}).ReserveKeyChange(ctx); none != nil || refused.Status != capability.RecordRefused {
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
	other, err := owner.Hold(ctx, HoldCommand{Holder: AuthorityChange})
	if err != nil || other.Release != nil || other.HeldBy != ConnectorStart {
		t.Fatal(other, err)
	}
	release()
	if reservation.Held(ctx) || reservation.Stands(ctx) {
		t.Fatal("the released reservation is still held")
	}
	// Held by another, a start is refused, and its old release frees nothing.
	change, err := owner.Hold(ctx, HoldCommand{Holder: AuthorityChange})
	if err != nil || change.Release == nil {
		t.Fatal(change, err)
	}
	if again, ok := reservation.HoldStart(ctx); ok || again != nil {
		t.Fatal("a second holder was let in")
	}
	release()
	if !reservation.Held(ctx) {
		t.Fatal("a stale release freed another's hold")
	}
}

func TestTheResumesHoldIsTheAuthoritysOwn(t *testing.T) {
	ctx := context.Background()
	owner := New(Dependencies{})
	hold := Reservation{Authority: owner}
	if hold.Held(ctx) {
		t.Fatal("a fresh owner holds nothing")
	}
	release, ok := hold.HoldStart(ctx)
	if !ok || !hold.Held(ctx) {
		t.Fatal("a free reservation was not taken")
	}
	// The one reservation: nobody else takes it meanwhile.
	if _, again := hold.HoldStart(ctx); again {
		t.Fatal("it was given twice")
	}
	release()
	if hold.Held(ctx) {
		t.Fatal("it stayed held")
	}
	// Held by a change of the authority, it is held for the resume too.
	change, err := owner.Hold(ctx, HoldCommand{Holder: AuthorityChange})
	if err != nil || change.Release == nil {
		t.Fatal(change, err)
	}
	if _, ok := hold.HoldStart(ctx); ok || !hold.Held(ctx) {
		t.Fatal("another's hold was not seen")
	}
}
