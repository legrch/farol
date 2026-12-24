package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// The expected digests are taken from the encoding the receipt used before
// the codec existed. Absent and empty collections differ, and HTML characters,
// line separators, invalid UTF-8, the zone and the nanoseconds all reach the
// digest.
func TestApprovalDigestIsByteStable(t *testing.T) {
	for name, tc := range map[string]struct {
		approval authority.Approval
		digest   string
	}{
		"absent": {authority.Approval{}, "b4f2facbdb760c8582c4c34e9e2b8d15273e71c8e60c0cd8b5748b612c075a32"},
		"empty": {authority.Approval{Workspaces: []authority.ApprovedWorkspace{}, ExcludedPaths: []authority.Exclusion{}, Capabilities: []authority.Capability{}},
			"855f44e693da28d0bd8f58202f0dcf65aa6170c715db3e9b3836587432c3c7ec"},
		"full": {authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 18446744073709551615, FilePolicy: authority.RootScopedFiles,
			Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/fixture/<a&b>/über-\u2028\u2029-日本", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"},
				GitMetadata: &authority.GitMetadata{GitDirectory: "/fixture/<g>&/.git", CommonDirectory: "/fixture/.git"}, GitHistoryApproved: true, ShellVerified: true}},
			ExcludedPaths: []authority.Exclusion{{WorkspaceID: "work", Path: "тайна/<secret>&\"q\"\\\t\x01\xff.txt", RestrictionSource: authority.ComputerApprovalSource}},
			Capabilities:  []authority.Capability{authority.List, authority.Read}, Network: authority.NoNetwork, Commands: authority.NoCommands,
			ExpiresAt: time.Date(2027, 1, 2, 3, 4, 5, 123456789, time.FixedZone("", 3*60*60))},
			"e16fef91e7901d0b6b783c7a921366b869aa86966caacf0d418d2747c068e1ca"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Digest{}.ApprovalDigest(tc.approval)
			if err != nil || got != tc.digest {
				t.Fatal(got, err)
			}
		})
	}
	// The one value the encoding refuses reports its error and no digest.
	if got, err := (Digest{}).ApprovalDigest(authority.Approval{ExpiresAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}); err == nil || got != "" {
		t.Fatal(got, err)
	}
}

// The scope digest covers exactly these bytes: the claimed request, the
// selection with the native proof filled in, and the native binding.
func TestConnectionCheckScopeDigestInputBytes(t *testing.T) {
	const want = `{"request":{"operationId":"00000000-0000-4000-8000-000000000001","fingerprint":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","profileId":"profile","ownerId":"owner","computerId":"computer"},"selected":{"mode":"status","appName":"a\u003cb\u003e\u0026c\u2028ж","model":"temporary-instant","tunnelId":"tunnel","workspaceId":"work","challenge":"","challengeDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","attachmentDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","computerGeneration":"1","documentDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"},"native":{"BuildID":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","BackendGeneration":"backend","RuntimeID":"runtime","ConnectorGeneration":"1","ComputerGeneration":"1","ChallengeDigest":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","ProofDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","ProofWorkspaceID":"work","ProofCurrent":true}}`
	d, a := strings.Repeat("d", 64), strings.Repeat("a", 64)
	input := client.ConnectionCheckScopeInput{
		Request:  domain.Request{OperationID: "00000000-0000-4000-8000-000000000001", Fingerprint: d, ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"},
		Selected: client.ConnectionCheckSelection{Mode: domain.Status, AppName: "a<b>&c\u2028ж", Model: "temporary-instant", TunnelID: "tunnel", WorkspaceID: "work", ChallengeDigest: d, AttachmentDigest: a, ComputerGeneration: "1", DocumentDigest: d},
		Native:   client.ConnectionCheckBinding{BuildID: d, BackendGeneration: "backend", RuntimeID: "runtime", ConnectorGeneration: "1", ComputerGeneration: "1", ChallengeDigest: d, ProofDigest: a, ProofWorkspaceID: "work", ProofCurrent: true},
	}
	digests := func(in client.ConnectionCheckScopeInput, want string) {
		t.Helper()
		sum := sha256.Sum256([]byte(want))
		if got, err := (Digest{}).ScopeDigest(in); err != nil || got != hex.EncodeToString(sum[:]) {
			t.Fatalf("scope digest %s %v is not the digest of %s", got, err, want)
		}
	}
	digests(input, want)
	// Every field has its own value, so a dropped or exchanged one shows.
	digests(client.ConnectionCheckScopeInput{
		Request:  domain.Request{OperationID: "1", Fingerprint: "2", ProfileID: "3", OwnerID: "4", ComputerID: "5"},
		Selected: client.ConnectionCheckSelection{Mode: "6", AppName: "7", Model: "8", TunnelID: "9", WorkspaceID: "10", Challenge: "11", ChallengeDigest: "12", AttachmentDigest: "13", ComputerGeneration: "14", DocumentDigest: "15"},
		Native:   client.ConnectionCheckBinding{BuildID: "16", BackendGeneration: "17", RuntimeID: "18", ConnectorGeneration: "19", ComputerGeneration: "20", ChallengeDigest: "21", ProofDigest: "22", ProofWorkspaceID: "23", ProofCurrent: true},
	}, `{"request":{"operationId":"1","fingerprint":"2","profileId":"3","ownerId":"4","computerId":"5"},"selected":{"mode":"6","appName":"7","model":"8","tunnelId":"9","workspaceId":"10","challenge":"11","challengeDigest":"12","attachmentDigest":"13","computerGeneration":"14","documentDigest":"15"},"native":{"BuildID":"16","BackendGeneration":"17","RuntimeID":"18","ConnectorGeneration":"19","ComputerGeneration":"20","ChallengeDigest":"21","ProofDigest":"22","ProofWorkspaceID":"23","ProofCurrent":true}}`)
	// No field is left out for being empty.
	digests(client.ConnectionCheckScopeInput{}, `{"request":{"operationId":"","fingerprint":"","profileId":"","ownerId":"","computerId":""},"selected":{"mode":"","appName":"","model":"","tunnelId":"","workspaceId":"","challenge":"","challengeDigest":"","attachmentDigest":"","computerGeneration":"","documentDigest":""},"native":{"BuildID":"","BackendGeneration":"","RuntimeID":"","ConnectorGeneration":"","ComputerGeneration":"","ChallengeDigest":"","ProofDigest":"","ProofWorkspaceID":"","ProofCurrent":false}}`)
}
