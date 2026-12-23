package connector

import "testing"

func TestPublishStopAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "publishStop", func(settings Settings, input Stop) (Delta, error) {
		return PublishStop(settings, input, recordNow)
	})
}
