package connector

import "testing"

func TestPrepareChallengeAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "prepareChallenge", func(settings Settings, input ChallengeRequest) (Delta, error) {
		return PrepareChallenge(settings, input, recordNow)
	})
}

func TestAttachAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "attach", func(settings Settings, input AttachmentProof) (Delta, error) {
		return Attach(settings, input, recordNow)
	})
}
