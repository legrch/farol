package connector

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"strings"
	"testing"
	"time"
)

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
		scope := check.Scope{WorkspaceID: tc.workspace, ChallengeDigest: tc.digest}
		if got := proof.Answers(scope); got != tc.answers {
			t.Fatal(name, "answers", got)
		}
		if got := proof.Challenged(tc.digest); got != tc.challenged {
			t.Fatal(name, "challenged", got)
		}
	}
}

func TestClaimRecordsKeepTheDesktopsMemberOrder(t *testing.T) {
	digest := strings.Repeat("a", 64)
	at := time.Date(2026, 10, 4, 9, 0, 1, 7_000_000, time.FixedZone("elsewhere", 3600))
	if ClaimName(digest) != "app-verification-"+digest+".json" {
		t.Error("the name is the one both writers use")
	}
	plain := `{"schema":1,"challengeSha256":"` + digest + `","attemptedAt":"2026-10-04T08:00:01.007Z"}` + "\n"
	if got := string(ClaimRecord(digest, at, nil)); got != plain {
		t.Errorf("claim\n%s", got)
	}
	scope := SeparateScope{TunnelID: "tunnel_fixture", AppName: "Farol", ConnectorGeneration: 2, ComputerGeneration: 3,
		RuntimeGeneration: "r", ChallengeSHA256: digest, BuildID: "b"}
	separate := `{"schema":2,"challengeSha256":"` + digest + `","attemptedAt":"2026-10-04T08:00:01.007Z",` +
		`"attemptId":"id","kind":"owner-authorized-separate-check","expected":{"ownerAuthorized":true,` +
		`"tunnelId":"tunnel_fixture","appName":"Farol","connectorGeneration":2,"computerGeneration":3,` +
		`"runtimeGeneration":"r","challengeSha256":"` + digest + `","buildId":"b","workspaceId":null},` +
		`"binding":{"buildId":"b","profileId":"p","backendGeneration":"g","runtimeId":"i","connectorGeneration":"2"},` +
		`"predecessorOutcome":"unknown"}` + "\n"
	got := string(ClaimRecord(digest, at, &SeparateClaim{AttemptID: "id", Expected: scope,
		Binding: wire.Binding{BuildID: "b", ProfileID: "p", BackendGeneration: "g", RuntimeID: "i", ConnectorGeneration: "2"}}))
	if got != separate {
		t.Errorf("separate claim\n%s", got)
	}
}
