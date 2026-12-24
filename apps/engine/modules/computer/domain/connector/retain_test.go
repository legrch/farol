package connector

import "testing"

func TestCaptureAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "capture", func(settings Settings, _ none) (Delta, error) {
		return Capture(settings)
	})
}

func TestRetainAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "retain", func(settings Settings, input struct {
		After Settings `json:"after"`
	}) (Delta, error) {
		return Retain(settings, input.After), nil
	})
}
