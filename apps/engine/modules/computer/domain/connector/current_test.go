package connector

import "testing"

// The step is held to the desktop's on its own; Apply's rows hold the guard.
func TestInvalidateAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "invalidate", func(settings Settings, _ none) (Delta, error) {
		return diff(settings, invalidate(settings)), nil
	})
}

func TestInvalidateNamesOnlyWhatIsStale(t *testing.T) {
	settings := Settings{Revision: 4, Connector: Connector{Generation: 2}, Computer: Computer{Generation: 1}}
	if !Invalidate(settings).Unchanged() {
		t.Fatal("nothing is stale")
	}
	settings.Connector.Runtime = &Runtime{ConnectorGeneration: 1}
	delta := Invalidate(settings)
	if delta.Revision != nil || delta.Connector == nil || *delta.Connector.Generation != 3 || delta.Connector.Runtime == nil || delta.Connect == nil {
		t.Fatalf("%+v", delta)
	}
	if got := Pending(settings); got.NeedsAction == nil || *got.NeedsAction != "Choose the verified tunnel-client executable." {
		t.Fatalf("%+v", got)
	}
}
