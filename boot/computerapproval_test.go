package boot

import (
	"encoding/json"
	"strings"
	"testing"

	settingsdesktop "github.com/legrch/farol/modules/computer/desktop/settings"
	"github.com/legrch/farol/modules/computer/domain/authority"
)

const desktopApprovalFixture = `{"ownerId":"owner","computerId":"computer","generation":7,"workspaces":[{"workspaceId":"work","root":"/selected/work","access":"write","rootIdentity":{"device":"18446744073709551615","inode":"9007199254740993"},"gitMetadata":{"gitDirectory":"/selected/git","commonDirectory":"/selected/common"},"gitHistoryApproved":true,"shellVerified":true}],"excludedPaths":[{"workspaceId":"work","path":"/selected/work/private"}],"capabilities":["workspace.list","workspace.read","workspace.shell"],"network":"none","commands":"workspace","expiresAt":1791050000000}`

func TestDesktopApprovalFilePolicyIsClosedAndReadIntentRetainsIt(t *testing.T) {
	for _, mode := range []string{"", "approved-roots-v1"} {
		raw := strings.Replace(desktopApprovalFixture, `"commands":"workspace"`, `"commands":"workspace","filePolicy":"`+mode+`"`, 1)
		approval, err := settingsdesktop.ParseApproval(json.RawMessage(raw), "owner", "computer")
		if err != nil || string(approval.FilePolicy) != mode {
			t.Fatal("trusted file policy lost", err)
		}
		policy, err := readIntentPolicy(approval, []string{"work"})
		if err != nil || policy.FilePolicy != approval.FilePolicy || len(policy.ExcludedPaths) != 1 {
			t.Fatal("read intent lost file policy or exclusions", err)
		}
	}
	for _, value := range []string{`"unknown"`, `null`, `true`, `1`} {
		raw := strings.Replace(desktopApprovalFixture, `"commands":"workspace"`, `"commands":"workspace","filePolicy":`+value, 1)
		if _, err := settingsdesktop.ParseApproval(json.RawMessage(raw), "owner", "computer"); err == nil {
			t.Fatal("invalid file policy admitted", value)
		}
	}
}
func TestReadIntentUsesOnlyPublishedRootsAndOriginalExpiry(t *testing.T) {
	approval, err := settingsdesktop.ParseApproval(json.RawMessage(desktopApprovalFixture), "owner", "computer")
	if err != nil {
		t.Fatal(err)
	}
	policy, err := readIntentPolicy(approval, []string{"work"})
	if err != nil {
		t.Fatal(err)
	}
	if policy.ExpiresAt != approval.ExpiresAt || policy.Commands != authority.NoCommands || policy.Network != authority.NoNetwork || len(policy.Workspaces) != 1 || policy.Workspaces[0].Root != "/selected/work" || policy.Workspaces[0].Access != authority.ReadAccess || len(policy.ExcludedPaths) != 1 || len(policy.Capabilities) != 2 {
		t.Fatalf("not narrowed: %+v", policy)
	}
	for _, ids := range [][]string{nil, {"unpublished"}, {"work", "work"}} {
		if _, err := readIntentPolicy(approval, ids); err == nil {
			t.Fatal("unselected scope")
		}
	}
	approval.Capabilities = []authority.Capability{authority.List}
	if _, err := readIntentPolicy(approval, []string{"work"}); err == nil {
		t.Fatal("inferred read capability")
	}
}
