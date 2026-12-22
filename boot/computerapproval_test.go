package boot

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

const desktopApprovalFixture = `{"ownerId":"owner","computerId":"computer","generation":7,"workspaces":[{"workspaceId":"work","root":"/selected/work","access":"write","rootIdentity":{"device":"18446744073709551615","inode":"9007199254740993"},"gitMetadata":{"gitDirectory":"/selected/git","commonDirectory":"/selected/common"},"gitHistoryApproved":true,"shellVerified":true}],"excludedPaths":[{"workspaceId":"work","path":"/selected/work/private"}],"capabilities":["workspace.list","workspace.read","workspace.shell"],"network":"none","commands":"workspace","expiresAt":1791050000000}`

func TestDesktopEmptyApprovalRequiresExplicitNoAccess(t *testing.T) {
	const raw = `{"ownerId":"owner","computerId":"computer","generation":7,"workspaces":[],"excludedPaths":[],"capabilities":[],"network":"none","commands":"none","expiresAt":1791050000000}`
	a, err := parseDesktopApproval(json.RawMessage(raw), "owner", "computer")
	if err != nil || !a.NoAccess() || a.Generation != 7 {
		t.Fatal("explicit connection-only approval refused", err)
	}
	for _, field := range []string{"workspaces", "excludedPaths", "capabilities"} {
		for _, value := range []string{"missing", "null", "true", `{}`} {
			t.Run(field+"/"+value, func(t *testing.T) {
				replacement := `"` + field + `":` + value + `,`
				if value == "missing" {
					replacement = ""
				}
				body := strings.Replace(raw, `"`+field+`":[],`, replacement, 1)
				if _, err := parseDesktopApproval(json.RawMessage(body), "owner", "computer"); err == nil {
					t.Fatal("incomplete empty approval accepted")
				}
			})
		}
	}
	for _, pair := range [][2]string{
		{`"capabilities":[]`, `"capabilities":["workspace.list"]`},
		{`"network":"none"`, `"network":"approved"`},
		{`"commands":"none"`, `"commands":"verification"`},
		{`"excludedPaths":[]`, `"excludedPaths":[{"workspaceId":"old","path":"/old"}]`},
		{`"generation":7`, `"generation":0`},
	} {
		if _, err := parseDesktopApproval(json.RawMessage(strings.Replace(raw, pair[0], pair[1], 1)), "owner", "computer"); err == nil {
			t.Fatal("empty approval retained authority or lost identity")
		}
	}
}

func TestDesktopApprovalPreservesExistingQualifiedProjection(t *testing.T) {
	approval, err := parseDesktopApproval(json.RawMessage(desktopApprovalFixture), "owner", "computer")
	if err != nil {
		t.Fatal(err)
	}
	w := approval.Workspaces[0]
	if w.RootIdentity.Device != "18446744073709551615" || w.RootIdentity.Inode != "9007199254740993" || !w.ShellVerified || !w.GitHistoryApproved || w.GitMetadata.CommonDirectory != "/selected/common" || approval.Generation != 7 || approval.ExpiresAt != time.UnixMilli(1791050000000).UTC() {
		t.Fatalf("projection changed: %+v", approval)
	}
	if approval.ExcludedPaths[0].RestrictionSource != authority.ComputerApprovalSource {
		t.Fatal("missing explicit approval provenance")
	}
}

func TestDesktopApprovalFilePolicyIsClosedAndReadIntentRetainsIt(t *testing.T) {
	for _, mode := range []string{"", "approved-roots-v1"} {
		raw := strings.Replace(desktopApprovalFixture, `"commands":"workspace"`, `"commands":"workspace","filePolicy":"`+mode+`"`, 1)
		approval, err := parseDesktopApproval(json.RawMessage(raw), "owner", "computer")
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
		if _, err := parseDesktopApproval(json.RawMessage(raw), "owner", "computer"); err == nil {
			t.Fatal("invalid file policy admitted", value)
		}
	}
}
func TestDesktopApprovalRejectsUnknownNullableAndLossyInputs(t *testing.T) {
	cases := map[string]string{
		"nested-extra":          strings.Replace(desktopApprovalFixture, `"device":"18446744073709551615"`, `"extra":1,"device":"18446744073709551615"`, 1),
		"unknown-capability":    strings.Replace(desktopApprovalFixture, `"workspace.shell"`, `"network.use"`, 1),
		"fractional-generation": strings.Replace(desktopApprovalFixture, `"generation":7`, `"generation":7.5`, 1),
		"unsafe-generation":     strings.Replace(desktopApprovalFixture, `"generation":7`, `"generation":9007199254740992`, 1),
		"null-proof":            strings.Replace(desktopApprovalFixture, `"shellVerified":true`, `"shellVerified":null`, 1),
		"duplicate-owner":       strings.Replace(desktopApprovalFixture, `"ownerId":"owner"`, `"ownerId":"owner","ownerId":"owner"`, 1),
		"numeric-root":          strings.Replace(desktopApprovalFixture, `"inode":"9007199254740993"`, `"inode":9007199254740993`, 1),
		"aliased-root":          strings.Replace(desktopApprovalFixture, `"inode":"9007199254740993"`, `"inode":"09007199254740993"`, 1),
		"zero-expiry":           strings.Replace(desktopApprovalFixture, `"expiresAt":1791050000000`, `"expiresAt":0`, 1),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := parseDesktopApproval(json.RawMessage(body), "owner", "computer"); err == nil {
				t.Fatal("invalid projection accepted")
			}
		})
	}
	if _, err := parseDesktopApproval(json.RawMessage(desktopApprovalFixture), "different-owner", "computer"); err == nil {
		t.Fatal("crossed owner")
	}
}
func TestReadIntentUsesOnlyPublishedRootsAndOriginalExpiry(t *testing.T) {
	approval, err := parseDesktopApproval(json.RawMessage(desktopApprovalFixture), "owner", "computer")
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

// P10d pin. Every bound and closed value refuses alone, with the one error text.
func TestDesktopApprovalRefusesEachBound(t *testing.T) {
	edit := func(old, new string) string {
		if !strings.Contains(desktopApprovalFixture, old) {
			t.Fatal("fixture lost", old)
		}
		return strings.Replace(desktopApprovalFixture, old, new, 1)
	}
	const workspaces = `"workspaces":[{"workspaceId":"work",`
	workspace := func(id string) string {
		return `{"workspaceId":"` + id + `","root":"/selected/` + id + `","access":"read","rootIdentity":{"device":"1","inode":"2"}}`
	}
	// many builds a fixture with count more entries ahead of the first one.
	many := func(field string, count int, entry func(int) string) string {
		entries := make([]string, count)
		for i := range entries {
			entries[i] = entry(i)
		}
		return edit(`"`+field+`":[`, `"`+field+`":[`+strings.Join(entries, ",")+`,`)
	}
	more := func(count int) string {
		return many("workspaces", count, func(i int) string { return workspace("w" + strconv.Itoa(i)) })
	}
	excluded := func(count int) string {
		return many("excludedPaths", count, func(i int) string {
			return `{"workspaceId":"work","path":"/selected/work/` + strconv.Itoa(i) + `"}`
		})
	}
	padded := func(size int) string {
		return desktopApprovalFixture + strings.Repeat(" ", size-len(desktopApprovalFixture))
	}
	for name, body := range map[string]string{
		"1048576 bytes": padded(1048576), "32 workspaces": more(31), "32 exclusions": excluded(31),
		"6 capabilities": edit(`"workspace.shell"`, `"workspace.shell","workspace.search","verification.run","workspace.write"`),
	} {
		if _, err := parseDesktopApproval(json.RawMessage(body), "owner", "computer"); err != nil {
			t.Fatal(name, "refused at its bound", err)
		}
	}
	for name, body := range map[string]string{
		"empty":                   "",
		"not an object":           `[]`,
		"over 1048576 bytes":      padded(1048577),
		"33 workspaces":           more(32),
		"33 exclusions":           excluded(32),
		"7 capabilities":          edit(`"workspace.shell"`, `"workspace.shell","workspace.search","verification.run","workspace.write","workspace.write"`),
		"duplicate capability":    edit(`"workspace.shell"`, `"workspace.read"`),
		"no capability":           edit(`["workspace.list","workspace.read","workspace.shell"]`, `[]`),
		"duplicate workspace":     edit(workspaces, `"workspaces":[`+workspace("work")+`,{"workspaceId":"work",`),
		"duplicate exclusion":     edit(`"excludedPaths":[`, `"excludedPaths":[{"workspaceId":"work","path":"/selected/work/private"},`),
		"unknown exclusion scope": edit(`"excludedPaths":[{"workspaceId":"work"`, `"excludedPaths":[{"workspaceId":"other"`),
		"invalid workspace id":    edit(workspaces, `"workspaces":[{"workspaceId":"",`),
		"invalid access":          edit(`"access":"write"`, `"access":"admin"`),
		"invalid network":         edit(`"network":"none"`, `"network":"open"`),
		"invalid commands":        edit(`"commands":"workspace"`, `"commands":"root"`),
		"zero device":             edit(`"device":"18446744073709551615"`, `"device":"0"`),
		"device over uint64":      edit(`"device":"18446744073709551615"`, `"device":"18446744073709551616"`),
		"zero generation":         edit(`"generation":7`, `"generation":0`),
		"negative generation":     edit(`"generation":7`, `"generation":-7`),
		"string generation":       edit(`"generation":7`, `"generation":"x"`),
		"missing expiry":          edit(`,"expiresAt":1791050000000`, ``),
		"fractional expiry":       edit(`"expiresAt":1791050000000`, `"expiresAt":1.5`),
		"null value":              edit(`"gitHistoryApproved":true`, `"gitHistoryApproved":null`),
		"null list element":       edit(`"capabilities":["workspace.list",`, `"capabilities":[null,"workspace.list",`),
		"unknown field":           edit(`"network":"none"`, `"extra":true,"network":"none"`),
		"trailing value":          desktopApprovalFixture + `{}`,
		"trailing garbage":        desktopApprovalFixture + `x`,
		"other computer":          edit(`"computerId":"computer"`, `"computerId":"other"`),
		"invalid owner":           edit(`"ownerId":"owner"`, `"ownerId":""`),
		"invalid computer":        edit(`"computerId":"computer"`, `"computerId":""`),
	} {
		ownerID, computerID := "owner", "computer"
		switch name {
		case "invalid owner":
			ownerID = ""
		case "invalid computer":
			computerID = ""
		}
		approval, err := parseDesktopApproval(json.RawMessage(body), ownerID, computerID)
		if err == nil || err.Error() != "COMPUTER_APPROVAL_INPUT_INVALID" || approval.OwnerID != "" || approval.Workspaces != nil {
			t.Fatal(name, "accepted or changed its refusal", err)
		}
	}
}

// P10d pin. The projection copies every workspace and exclusion field.
func TestDesktopApprovalProjectsEveryField(t *testing.T) {
	approval, err := parseDesktopApproval(json.RawMessage(desktopApprovalFixture), "owner", "computer")
	if err != nil {
		t.Fatal(err)
	}
	want := authority.Approval{OwnerID: "owner", ComputerID: "computer", Generation: 7,
		Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/selected/work", Access: authority.WriteAccess,
			RootIdentity: authority.RootIdentity{Device: "18446744073709551615", Inode: "9007199254740993"},
			GitMetadata:  &authority.GitMetadata{GitDirectory: "/selected/git", CommonDirectory: "/selected/common"}, GitHistoryApproved: true, ShellVerified: true}},
		ExcludedPaths: []authority.Exclusion{{WorkspaceID: "work", Path: "/selected/work/private", RestrictionSource: authority.ComputerApprovalSource}},
		Capabilities:  []authority.Capability{authority.List, authority.Read, authority.Shell}, Network: authority.NoNetwork, Commands: authority.WorkspaceCommands,
		ExpiresAt: time.UnixMilli(1791050000000).UTC()}
	if !reflect.DeepEqual(approval, want) {
		t.Fatalf("projection changed: %+v", approval)
	}
}
