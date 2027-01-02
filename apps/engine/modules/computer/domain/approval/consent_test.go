package approval

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func TestConsentReplaysDesktopRows(t *testing.T) {
	for _, r := range rows(t) {
		t.Run(r.Name, func(t *testing.T) {
			computer, _ := r.facts()
			before, _ := r.facts()
			if got := string(Consent(computer)); got != r.Consent {
				t.Fatalf("consent\n got %s\nwant %s", got, r.Consent)
			}
			if got := Digest(computer); got != r.ConsentDigest {
				t.Fatalf("digest %s, want %s", got, r.ConsentDigest)
			}
			if !reflect.DeepEqual(computer, before) {
				t.Fatal("saved settings were changed")
			}
		})
	}
}

// Only owner choices move the digest. Observations must not, or an original
// stop could no longer recognize the consent it recorded.
func TestDigestFollowsOwnerChoicesOnly(t *testing.T) {
	saved := func() snapshot.Computer {
		return snapshot.Computer{
			ComputerID: "computer",
			Generation: 1,
			Commands:   authority.VerificationCommands,
			Workspaces: []snapshot.Workspace{{
				WorkspaceID: "work",
				Root:        "/work",
				Access:      authority.ReadAccess,
			}},
		}
	}
	want := Digest(saved())
	observed := saved()
	observed.Generation = 9
	observed.Workspaces[0].RootIdentity = &authority.RootIdentity{
		Device: "1",
		Inode:  "2",
	}
	observed.Workspaces[0].GitMetadata = &authority.GitMetadata{GitDirectory: "/work/.git"}
	observed.Workspaces[0].AccessCheck = &snapshot.AccessCheck{ComputerGeneration: 9}
	if Digest(observed) != want {
		t.Fatal("an observation changed the consent")
	}
	yes := true
	for name, change := range map[string]func(*snapshot.Computer){
		"computer":    func(c *snapshot.Computer) { c.ComputerID = "other" },
		"folder":      func(c *snapshot.Computer) { c.Workspaces[0].Root = "/other" },
		"access":      func(c *snapshot.Computer) { c.Workspaces[0].Access = authority.WriteAccess },
		"restriction": func(c *snapshot.Computer) { c.Workspaces[0].ExcludedPaths = []string{"/work/private"} },
		"history":     func(c *snapshot.Computer) { c.Workspaces[0].GitHistoryApproved = &yes },
		"commands":    func(c *snapshot.Computer) { c.Commands = authority.WorkspaceCommands },
		"policy":      func(c *snapshot.Computer) { c.FilePolicy = authority.RootScopedFiles },
	} {
		changed := saved()
		change(&changed)
		if Digest(changed) == want {
			t.Error(name, "did not change the consent")
		}
	}
}

func TestFullCommandsWithoutFolderEvidence(t *testing.T) {
	for _, folders := range [][]snapshot.Workspace{nil, {{WorkspaceID: "unbound"}}} {
		computer := snapshot.Computer{
			Commands:   authority.FullCommands,
			Workspaces: folders,
		}
		got := Derive(computer, snapshot.Readiness{}, time.Unix(1, 0))
		if got.Unbound || !got.Approval.WithoutFolders() {
			t.Fatalf("%+v", got)
		}
		if !strings.Contains(string(Consent(computer)), `"network":"approved","commands":"full"`) || !strings.Contains(string(Consent(computer)), `"workspace.shell"`) {
			t.Fatal(string(Consent(computer)))
		}
	}
}
