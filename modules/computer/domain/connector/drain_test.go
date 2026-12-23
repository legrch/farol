package connector

import "testing"

func TestDrainResumesLikeTheDesktop(t *testing.T) {
	answers(t, "drain", func(t *testing.T, input struct {
		Drain
		Current Restorable `json:"current"`
	}) any {
		return map[string]any{"resumes": input.Resumes(input.Current)}
	})
}
