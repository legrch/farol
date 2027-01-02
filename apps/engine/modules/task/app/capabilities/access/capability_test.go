package access_test

import (
	"testing"

	accesscap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/access"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestNewNeedsAnOrigin(t *testing.T) {
	e := handofffixture.Start(t)
	whole := accesscap.Deps{
		Origin: e.Grant.Origin,
		Work:   e,
		Agents: e,
		Clock:  e,
	}
	if c, err := accesscap.New(whole); c == nil || err != nil {
		t.Fatal(c, err)
	}
	without := whole
	without.Origin.OwnerID, without.Origin.ProfileID, without.Origin.BackendGeneration = "", "", ""
	if c, err := accesscap.New(without); c != nil || err != domain.ErrUnavailable {
		t.Fatal(c, err)
	}
}
