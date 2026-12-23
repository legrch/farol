package resume

import (
	"context"
	"testing"

	authorityapp "github.com/legrch/farol/modules/computer/app/services/authority"
)

// starting is the authority's owner as a start would hold it. Its question
// whether it is held is not on that owner yet and is scripted.
type starting struct {
	owner *authorityapp.Service
	held  bool
}

func (s *starting) Held(context.Context) bool { return s.held }

func (s *starting) HoldStart(ctx context.Context) (func(), bool) {
	result, err := s.owner.Hold(ctx, authorityapp.HoldCommand{Holder: authorityapp.ConnectorStart})
	if err != nil || result.Release == nil {
		return nil, false
	}
	return func() { result.Release(authorityapp.Released{}) }, true
}

func TestTheReservationHoldIsTheAuthoritysOwn(t *testing.T) {
	owner := &starting{owner: authorityapp.New(authorityapp.Dependencies{})}
	hold := Reservation{Owner: owner}
	release, ok := hold.Hold()
	if !ok {
		t.Fatal("a free reservation was refused")
	}
	// The one reservation: nobody else takes it meanwhile.
	if _, again := hold.Hold(); again {
		t.Fatal("it was given twice")
	}
	release()
	second, ok := hold.Hold()
	if !ok {
		t.Fatal("it stayed held")
	}
	second()
	if hold.Held() {
		t.Fatal("held")
	}
	if owner.held = true; !hold.Held() {
		t.Fatal("the owner's answer was not passed")
	}
}
