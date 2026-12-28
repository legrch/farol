package connector

import (
	"strings"
	"testing"
)

func TestPendingAppCheckAnswersLikeTheDesktop(t *testing.T) {
	replay(t, "recordPending", func(settings Settings, input struct {
		RuntimeGeneration string `json:"runtimeGeneration"`
	}) (Delta, error) {
		return RecordPending(settings, input.RuntimeGeneration)
	})
	replay(t, "clearPending", ClearPending)
}

func TestAProofAnswersTheScopeOfItsWorkspaceAndChallenge(t *testing.T) {
	proof := ConnectorVerification{WorkspaceID: "work", ChallengeDigest: [32]byte{0: 0xab, 31: 0x01}}
	digest := "ab" + strings.Repeat("00", 30) + "01"
	for name, tc := range map[string]struct {
		workspace, digest   string
		answers, challenged bool
	}{
		"equal":             {"work", digest, true, true},
		"other workspace":   {"other", digest, false, true},
		"other challenge":   {"work", strings.Repeat("00", 32), false, false},
		"upper-case digest": {"work", strings.ToUpper(digest), false, false},
		"empty digest":      {"work", "", false, false},
	} {
		scope := Scope{WorkspaceID: tc.workspace, ChallengeDigest: tc.digest}
		if got := proof.Answers(scope); got != tc.answers {
			t.Fatal(name, "answers", got)
		}
		if got := proof.Challenged(tc.digest); got != tc.challenged {
			t.Fatal(name, "challenged", got)
		}
	}
}
