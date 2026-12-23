package connector

import (
	"strings"
	"testing"
	"time"
)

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
		Binding: Binding{BuildID: "b", ProfileID: "p", BackendGeneration: "g", RuntimeID: "i", ConnectorGeneration: "2"}}))
	if got != separate {
		t.Errorf("separate claim\n%s", got)
	}
}
