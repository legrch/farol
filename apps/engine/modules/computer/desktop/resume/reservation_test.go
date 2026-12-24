package resume

import (
	"context"
	"testing"

	authorityapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/desktop/start"
)

func TestTheReservationHoldIsTheAuthoritysOwn(t *testing.T) {
	ctx := context.Background()
	owner := authorityapp.New(authorityapp.Dependencies{})
	hold := Reservation{Owner: start.Reservation{Authority: owner}}
	if hold.Held() {
		t.Fatal("a fresh owner holds nothing")
	}
	release, ok := hold.Hold()
	if !ok || !hold.Held() {
		t.Fatal("a free reservation was not taken")
	}
	// The one reservation: nobody else takes it meanwhile.
	if _, again := hold.Hold(); again {
		t.Fatal("it was given twice")
	}
	release()
	if hold.Held() {
		t.Fatal("it stayed held")
	}
	// Held by a change of the authority, it is held for the resume too.
	change, err := owner.Hold(ctx, authorityapp.HoldCommand{Holder: authorityapp.AuthorityChange})
	if err != nil || change.Release == nil {
		t.Fatal(change, err)
	}
	if _, ok := hold.Hold(); ok || !hold.Held() {
		t.Fatal("another's hold was not seen")
	}
}
