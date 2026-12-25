package connector

import "testing"

func TestPendingAppCheckAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "recordPending", func(settings Settings, input struct {
		RuntimeGeneration string `json:"runtimeGeneration"`
	}) (Delta, error) {
		return RecordPending(settings, input.RuntimeGeneration)
	})
	replay(t, "clearPending", ClearPending)
}
