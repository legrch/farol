package connector

import (
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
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
		"empty": {authority.Approval{
			Workspaces:    []authority.ApprovedWorkspace{},
			ExcludedPaths: []authority.Exclusion{},
			Capabilities:  []authority.Capability{},
		},
			"855f44e693da28d0bd8f58202f0dcf65aa6170c715db3e9b3836587432c3c7ec"},
		"full": {authority.Approval{
			OwnerID:    "owner",
			ComputerID: "computer",
			Generation: 18446744073709551615,
			FilePolicy: authority.RootScopedFiles,
			Workspaces: []authority.ApprovedWorkspace{{
				WorkspaceID: "work",
				Root:        "/fixture/<a&b>/über-\u2028\u2029-日本",
				Access:      authority.WriteAccess,
				RootIdentity: authority.RootIdentity{
					Device: "1",
					Inode:  "2",
				},
				GitMetadata: &authority.GitMetadata{
					GitDirectory:    "/fixture/<g>&/.git",
					CommonDirectory: "/fixture/.git",
				},
				GitHistoryApproved: true,
				ShellVerified:      true,
			}},
			ExcludedPaths: []authority.Exclusion{{
				WorkspaceID:       "work",
				Path:              "тайна/<secret>&\"q\"\\\t\x01\xff.txt",
				RestrictionSource: authority.ComputerApprovalSource,
			}},
			Capabilities: []authority.Capability{authority.List, authority.Read},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
			ExpiresAt:    time.Date(2027, 1, 2, 3, 4, 5, 123456789, time.FixedZone("", 3*60*60)),
		},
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
