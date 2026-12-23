package connector

import "testing"

// The step is held to the desktop's on its own; Apply's rows hold the guard.
func TestInvalidateAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "invalidate", func(settings Settings, _ none) (Delta, error) {
		return diff(settings, invalidate(settings)), nil
	})
}
