package connector

import "testing"

func TestInvalidateAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "invalidate", func(settings Settings, _ none) (Delta, error) {
		return Invalidate(settings), nil
	})
}
