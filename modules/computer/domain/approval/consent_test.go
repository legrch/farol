package approval

import (
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/settings"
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
	saved := func() settings.Computer {
		return settings.Computer{ComputerID: "computer", Generation: 1, Commands: authority.VerificationCommands, Workspaces: []settings.Workspace{{WorkspaceID: "work", Root: "/work", Access: authority.ReadAccess}}}
	}
	want := Digest(saved())
	observed := saved()
	observed.Generation = 9
	observed.Workspaces[0].RootIdentity = &authority.RootIdentity{Device: "1", Inode: "2"}
	observed.Workspaces[0].GitMetadata = &authority.GitMetadata{GitDirectory: "/work/.git"}
	observed.Workspaces[0].AccessCheck = &settings.AccessCheck{ComputerGeneration: 9}
	if Digest(observed) != want {
		t.Fatal("an observation changed the consent")
	}
	yes := true
	for name, change := range map[string]func(*settings.Computer){
		"computer":    func(c *settings.Computer) { c.ComputerID = "other" },
		"folder":      func(c *settings.Computer) { c.Workspaces[0].Root = "/other" },
		"access":      func(c *settings.Computer) { c.Workspaces[0].Access = authority.WriteAccess },
		"restriction": func(c *settings.Computer) { c.Workspaces[0].ExcludedPaths = []string{"/work/private"} },
		"history":     func(c *settings.Computer) { c.Workspaces[0].GitHistoryApproved = &yes },
		"commands":    func(c *settings.Computer) { c.Commands = authority.WorkspaceCommands },
		"policy":      func(c *settings.Computer) { c.FilePolicy = authority.RootScopedFiles },
	} {
		changed := saved()
		change(&changed)
		if Digest(changed) == want {
			t.Error(name, "did not change the consent")
		}
	}
}
