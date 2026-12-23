package connector

import "testing"

func TestObserveRuntimeAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "observeRuntime", func(settings Settings, input RuntimeObservation) (Delta, error) {
		return ObserveRuntime(settings, input, recordNow)
	})
}
