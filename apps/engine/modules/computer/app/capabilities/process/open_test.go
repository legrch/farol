package process

import (
	"context"
	"sync"
	"testing"
)

// Path-bound approval: a reboot renumbers the volume, so the approval's saved
// pair goes stale while the seal carries the live preparation witness. Start
// joins the approval by workspace ID and path and still dispatches once.
func TestStartAcceptsRenumberedSavedPairAndDispatchesOnce(t *testing.T) {
	s, _, e, _, p := setup(t)
	e.a.Workspaces[0].RootIdentity.Device = "16777233"
	start(t, s)
	if p.calls != 1 {
		t.Fatal("renumbered saved pair did not dispatch exactly once")
	}
}

func TestConnectorConstructorBindsOriginalComputerBeforeEffects(t *testing.T) {
	for _, mode := range []string{"owner", "computer", "generation", "invalid-scope"} {
		t.Run(mode, func(t *testing.T) {
			_, c, original, r, p := setup(t)
			selected := connectorScopeDouble()
			switch mode {
			case "owner":
				selected.OwnerID = "foreign"
			case "computer":
				original.p.Grant.ComputerID = "foreign"
				original.a.ComputerID = "foreign"
			case "generation":
				original.p.Grant.ComputerGeneration++
				original.a.Generation++
			case "invalid-scope":
				selected.Host.LaunchDigest = "bad"
			}
			s, err := opened("operation", selected, original, p, r, &sync.Mutex{}, c)
			if err == nil {
				_, err = s.Dispatch(context.Background())
			}
			if err == nil || p.calls != 0 || r.calls != 0 {
				t.Fatal("crossed original selection reached an effect")
			}
		})
	}
}

func connectorStarted(t *testing.T) (*live, *prepared, *testClock, *startedExecution, *reservation) {
	t.Helper()
	_, c, original, r, p := setup(t)
	scope := connectorScopeDouble()
	s, err := opened("operation", scope, original, p, r, &sync.Mutex{}, c)
	if err != nil {
		t.Fatal(err)
	}
	// Constructor copied original correlation before any effect.
	scope.Host.ProfileID = "caller-replacement"
	if s.connector.Host.ProfileID != "profile" || p.calls != 0 || r.calls != 0 {
		t.Fatal("constructor did IO or retained mutable input")
	}
	start(t, s)
	return s, p, c, original, r
}
