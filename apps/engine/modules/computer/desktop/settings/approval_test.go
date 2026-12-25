package settings

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/pkg/envelope"
)

const approvalFixture = `{"ownerId":"owner","computerId":"computer","generation":7,"workspaces":[{"workspaceId":"work","root":"/selected/work","access":"write","rootIdentity":{"device":"18446744073709551615","inode":"9007199254740993"},"gitMetadata":{"gitDirectory":"/selected/git","commonDirectory":"/selected/common"},"gitHistoryApproved":true,"shellVerified":true}],"excludedPaths":[{"workspaceId":"work","path":"/selected/work/private"}],"capabilities":["workspace.list","workspace.read","workspace.shell"],"network":"none","commands":"workspace","expiresAt":1791050000000}`

func TestDesktopEmptyApprovalRequiresExplicitNoAccess(t *testing.T) {
	const raw = `{"ownerId":"owner","computerId":"computer","generation":7,"workspaces":[],"excludedPaths":[],"capabilities":[],"network":"none","commands":"none","expiresAt":1791050000000}`
	a, err := ParseApproval(json.RawMessage(raw), "owner", "computer")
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
				if _, err := ParseApproval(json.RawMessage(body), "owner", "computer"); err == nil {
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
		if _, err := ParseApproval(json.RawMessage(strings.Replace(raw, pair[0], pair[1], 1)), "owner", "computer"); err == nil {
			t.Fatal("empty approval retained authority or lost identity")
		}
	}
}

func TestDesktopApprovalPreservesExistingQualifiedProjection(t *testing.T) {
	approval, err := ParseApproval(json.RawMessage(approvalFixture), "owner", "computer")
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

func TestDesktopApprovalRejectsUnknownNullableAndLossyInputs(t *testing.T) {
	cases := map[string]string{
		"nested-extra":          strings.Replace(approvalFixture, `"device":"18446744073709551615"`, `"extra":1,"device":"18446744073709551615"`, 1),
		"unknown-capability":    strings.Replace(approvalFixture, `"workspace.shell"`, `"network.use"`, 1),
		"fractional-generation": strings.Replace(approvalFixture, `"generation":7`, `"generation":7.5`, 1),
		"unsafe-generation":     strings.Replace(approvalFixture, `"generation":7`, `"generation":9007199254740992`, 1),
		"null-proof":            strings.Replace(approvalFixture, `"shellVerified":true`, `"shellVerified":null`, 1),
		"duplicate-owner":       strings.Replace(approvalFixture, `"ownerId":"owner"`, `"ownerId":"owner","ownerId":"owner"`, 1),
		"numeric-root":          strings.Replace(approvalFixture, `"inode":"9007199254740993"`, `"inode":9007199254740993`, 1),
		"aliased-root":          strings.Replace(approvalFixture, `"inode":"9007199254740993"`, `"inode":"09007199254740993"`, 1),
		"zero-expiry":           strings.Replace(approvalFixture, `"expiresAt":1791050000000`, `"expiresAt":0`, 1),
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseApproval(json.RawMessage(body), "owner", "computer"); err == nil {
				t.Fatal("invalid projection accepted")
			}
		})
	}
	if _, err := ParseApproval(json.RawMessage(approvalFixture), "different-owner", "computer"); err == nil {
		t.Fatal("crossed owner")
	}
}

// P10d pin. Every bound and closed value refuses alone, with the one error text.
func TestDesktopApprovalRefusesEachBound(t *testing.T) {
	edit := func(old, new string) string {
		if !strings.Contains(approvalFixture, old) {
			t.Fatal("fixture lost", old)
		}
		return strings.Replace(approvalFixture, old, new, 1)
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
		return approvalFixture + strings.Repeat(" ", size-len(approvalFixture))
	}
	for name, body := range map[string]string{
		"1048576 bytes": padded(1048576), "32 workspaces": more(31), "32 exclusions": excluded(31),
		"6 capabilities": edit(`"workspace.shell"`, `"workspace.shell","workspace.search","verification.run","workspace.write"`),
	} {
		if _, err := ParseApproval(json.RawMessage(body), "owner", "computer"); err != nil {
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
		"trailing value":          approvalFixture + `{}`,
		"trailing garbage":        approvalFixture + `x`,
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
		approval, err := ParseApproval(json.RawMessage(body), ownerID, computerID)
		if err == nil || err.Error() != "COMPUTER_APPROVAL_INPUT_INVALID" || approval.OwnerID != "" || approval.Workspaces != nil {
			t.Fatal(name, "accepted or changed its refusal", err)
		}
	}
}

// P10d pin. The projection copies every workspace and exclusion field.
func TestDesktopApprovalProjectsEveryField(t *testing.T) {
	approval, err := ParseApproval(json.RawMessage(approvalFixture), "owner", "computer")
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

func TestApprovalFilePolicyIsClosed(t *testing.T) {
	for _, mode := range []string{"", "approved-roots-v1"} {
		raw := strings.Replace(approvalFixture, `"commands":"workspace"`, `"commands":"workspace","filePolicy":"`+mode+`"`, 1)
		approval, err := ParseApproval(json.RawMessage(raw), "owner", "computer")
		if err != nil || string(approval.FilePolicy) != mode {
			t.Fatal("trusted file policy lost", err)
		}
	}
	for _, value := range []string{`"unknown"`, `null`, `true`, `1`} {
		raw := strings.Replace(approvalFixture, `"commands":"workspace"`, `"commands":"workspace","filePolicy":`+value, 1)
		if _, err := ParseApproval(json.RawMessage(raw), "owner", "computer"); err == nil {
			t.Fatal("invalid file policy admitted", value)
		}
	}
}

// Only the declared name of a field at its own level and a real JSON number are
// accepted. Go's decoder otherwise matches a key in any letter case, so an alias
// can replace the field beside it, and reads a quoted number into json.Number.
func TestDesktopApprovalAcceptsOnlyExactNamesAndNumbers(t *testing.T) {
	full := strings.Replace(approvalFixture, `"commands":"workspace"`, `"commands":"workspace","filePolicy":"approved-roots-v1"`, 1)
	var document map[string]any
	decoder := json.NewDecoder(strings.NewReader(full))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		t.Fatal(err)
	}
	encoded := func() string {
		raw, err := json.Marshal(document)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	cases := map[string]string{}
	// aliases renames, then doubles, every key of every object in the document.
	var aliases func(level string, value any)
	aliases = func(level string, value any) {
		switch v := value.(type) {
		case []any:
			for _, x := range v {
				aliases(level, x)
			}
		case map[string]any:
			names := make([]string, 0, len(v))
			for name := range v {
				names = append(names, name)
			}
			for _, name := range names {
				x, alias := v[name], strings.ToUpper(name[:1])+name[1:]
				v[alias] = x
				cases[level+"."+name+" doubled"] = encoded()
				delete(v, name)
				cases[level+"."+name+" aliased"] = encoded()
				delete(v, alias)
				v[name] = x
				aliases(level+"."+name, x)
			}
		}
	}
	aliases("approval", document)
	// The top level has ten names and a workspace seven.
	if len(cases) != 2*(10+7+2+2+2) {
		t.Fatal("fixture lost a level", len(cases))
	}
	if _, err := ParseApproval(json.RawMessage(encoded()), "owner", "computer"); err != nil {
		t.Fatal("undoubled document refused", err)
	}
	for name, pair := range map[string][2]string{
		"later alias replaces root":      {`"root":"/selected/work"`, `"root":"/selected/work","Root":"/"`},
		"later alias replaces owner":     {`"ownerId":"owner"`, `"ownerId":"other","OwnerID":"owner"`},
		"later alias widens commands":    {`"commands":"workspace"`, `"commands":"none","COMMANDS":"workspace"`},
		"folded letter":                  {`"network":"none"`, `"networ` + "\u212a" + `":"none"`},
		"quoted generation":              {`"generation":7`, `"generation":"7"`},
		"quoted expiry":                  {`"expiresAt":1791050000000`, `"expiresAt":"1791050000000"`},
		"boolean generation":             {`"generation":7`, `"generation":true`},
		"object expiry":                  {`"expiresAt":1791050000000`, `"expiresAt":{}`},
		"name declared at another level": {`"access":"write"`, `"access":"write","path":"/selected/work"`},
	} {
		if !strings.Contains(full, pair[0]) {
			t.Fatal("fixture lost", pair[0])
		}
		cases[name] = strings.Replace(full, pair[0], pair[1], 1)
	}
	for name, body := range cases {
		approval, err := ParseApproval(json.RawMessage(body), "owner", "computer")
		if err == nil || err.Error() != "COMPUTER_APPROVAL_INPUT_INVALID" || approval.OwnerID != "" || approval.Workspaces != nil {
			t.Error(name, "accepted or changed its refusal", err)
		}
	}
}

func TestDesktopApprovalFilePolicyIsClosedAndReadIntentRetainsIt(t *testing.T) {
	for _, mode := range []string{"", "approved-roots-v1"} {
		raw := strings.Replace(approvalFixture, `"commands":"workspace"`, `"commands":"workspace","filePolicy":"`+mode+`"`, 1)
		approval, err := ParseApproval(json.RawMessage(raw), "owner", "computer")
		if err != nil || string(approval.FilePolicy) != mode {
			t.Fatal("trusted file policy lost", err)
		}
		policy, err := readIntentPolicy(approval, []string{"work"})
		if err != nil || policy.FilePolicy != approval.FilePolicy || len(policy.ExcludedPaths) != 1 {
			t.Fatal("read intent lost file policy or exclusions", err)
		}
	}
	for _, value := range []string{`"unknown"`, `null`, `true`, `1`} {
		raw := strings.Replace(approvalFixture, `"commands":"workspace"`, `"commands":"workspace","filePolicy":`+value, 1)
		if _, err := ParseApproval(json.RawMessage(raw), "owner", "computer"); err == nil {
			t.Fatal("invalid file policy admitted", value)
		}
	}
}

func TestReadIntentUsesOnlyPublishedRootsAndOriginalExpiry(t *testing.T) {
	approval, err := ParseApproval(json.RawMessage(approvalFixture), "owner", "computer")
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

// readIntentPolicy narrows an approval as the composed read intent does, with the
// desktop ID rule and the store's refusal.
func readIntentPolicy(a authority.Approval, ids []string) (authority.Policy, error) {
	return intentsvc.Policy(a, ids, envelope.ValidID, workspacect.StoreUnavailable)
}
