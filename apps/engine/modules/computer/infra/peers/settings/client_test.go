package settings

import (
	"context"
	"errors"
	"strings"
	"testing"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	settingssvc "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	settingspeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

// compose builds the real decoder, model-policy service and comparison service
// exactly as boot does.
func compose() func(context.Context, []byte, []byte) (bool, error) {
	policyRule := policycap.New(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: []string{"codex"},
	})
	return Client{owner: settingspeer.New(settingssvc.New(settingsclient.JSONDecoder{}, policyRule, settingsclient.JSONComparator{}))}.compared
}

// Synthetic saved settings prove CPU-only comparison, never host, account or
// provider readiness. The fixture is a private copy so this file moves alone.
const compareParsedFixture = `{"status":"parsed",
 "tasks":{"defaultHarness":"other","harnesses":{
   "other":{"defaultModel":"other","models":{"other":{"model":"unimplemented-model"}}},
   "codex":{"defaultModel":"preferred","models":{"preferred":{"model":"fixture-model-v4","defaultEffort":"high"},"spare":{"model":"fixture-spare"}}}}},
 "nativeHosts":{"generation":"7","route":{
   "transport":"codex-shared-proxy/v1","harness":"codex","workspaceId":"writer","projectId":"project",
   "socketPath":"/fixture/proxy.sock","expectedCodexHome":"/fixture/codex-home","projectRoot":"/fixture/project",
   "projectIdentity":{"device":"1","inode":"100"},"gitCommonDirectory":"/fixture/project/.git",
   "execution":{"sandbox":"workspace-write","approvalPolicy":"on-request"},"hostGeneration":7,"computerGeneration":11,
   "approvedAt":"2026-10-04T09:50:00.000Z","expiresAt":1791109800000},
   "host":{"executablePath":"/fixture/bin/codex","executableSha256":"aaa","version":"1.2.3","protocol":"codex-app-server/v2",
   "schemaSha256":"bbb","verifiedAt":"2026-10-04T09:00:00.000Z","liveVerification":null,"agentVerification":null,
   "localVerification":{"executableSha256":"aaa","schemaSha256":"bbb","buildId":"eee","verifiedAt":"2026-10-04T09:00:00.000Z"},
   "taskSource":{"hostGeneration":7,
     "localVerification":{"executableSha256":"aaa","schemaSha256":"bbb","buildId":"eee","verifiedAt":"2026-10-04T09:00:00.000Z"},
     "evidence":{"handoff":{"executablePath":"/fixture/bin/codex","executableSha256":"aaa","baseSchemaSha256":"bbb","status":"supported",
       "contract":{"version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"ccc","projectBoundCreateStatus":true}},
     "followup":{"executablePath":"/fixture/bin/codex","executableSha256":"aaa","baseSchemaSha256":"bbb","status":"supported",
       "contract":{"kind":"codex-followup-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"ccc","schemaSha256":"ddd"}}}}}},
 "computer":{"computerId":"computer","generation":"11","workspaces":[{
   "workspaceId":"writer","root":"/fixture/writer","access":"write","excludedPaths":[],"gitHistoryApproved":true,
   "rootIdentity":{"device":"18446744073709551615","inode":"9007199254740993"},
   "gitMetadata":{"gitDirectory":"/fixture/project/.git/worktrees/writer","commonDirectory":"/fixture/project/.git"}}]},
 "setup":{"verified":{"profile":"distinct-profile","configRevision":11,"workspaceId":"writer","runtimeGeneration":"desktop-runtime",
   "buildId":"fff","protocol":"desktop-computer-fixture","verifiedAt":"2026-10-04T09:00:00.000Z"},"reachable":"reachable","outcomeUnknown":false}}`

const compareInvalidFixture = `{"status":"settings-invalid"}`

var compareChangedFixture = strings.Replace(compareParsedFixture, "fixture-model-v4", "fixture-model-v5", 1)

// comparing answers as it is told and keeps what it was asked.
type comparing struct {
	asked  settingspeer.Request
	answer *settingspeer.Response
	fails  error
}

func (c *comparing) Compare(_ context.Context, request settingspeer.Request) (*settingspeer.Response, error) {
	c.asked = request
	return c.answer, c.fails
}

func TestTasksCompareTheFactsOfBothDocuments(t *testing.T) {
	owner := &comparing{answer: &settingspeer.Response{Changed: true}}
	first, err := document.Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	changed, err := Client{owner: owner}.Changed(t.Context(), peerport.ChangedParams{
		Before: first,
		After:  first.With("computer.generation", 2.0),
	})
	before, after := string(owner.asked.Before), string(owner.asked.Candidate)
	if err != nil || !changed || !strings.Contains(before, `"generation":"1"`) || !strings.Contains(after, `"generation":"2"`) {
		t.Fatalf("%v %v\n%s\n%s", changed, err, before, after)
	}
	for _, failing := range []*comparing{{}, {answer: &settingspeer.Response{}, fails: errors.New("unavailable")}} {
		if changed, err := (Client{owner: failing}).Changed(t.Context(), peerport.ChangedParams{
			Before: first,
			After:  first,
		}); changed || err == nil || err.Error() != "TASK_CURRENT_SETTINGS_UNAVAILABLE" {
			t.Fatal(changed, err)
		}
	}
}

func TestComparedAnswersChangeOrEquality(t *testing.T) {
	invalid, parsed := compareInvalidFixture, compareParsedFixture
	for name, row := range map[string]struct {
		before    string
		candidate string
		changed   bool
	}{
		"equal":                {parsed, parsed, false},
		"changed":              {parsed, compareChangedFixture, true},
		"reversed":             {compareChangedFixture, parsed, true},
		"invalid on both":      {invalid, invalid, false},
		"became parsed":        {invalid, parsed, true},
		"became invalid":       {parsed, invalid, true},
		"whitespace only":      {parsed, strings.ReplaceAll(parsed, "\n", ""), false},
		"at the fact bound":    {invalid + strings.Repeat(" ", 1048576-len(invalid)), invalid, false},
		"invalid with padding": {invalid, " " + invalid + " ", false},
	} {
		if changed, err := compose()(t.Context(), []byte(row.before), []byte(row.candidate)); err != nil || changed != row.changed {
			t.Error(name, changed, err)
		}
	}
}

func TestComparedNeverAnswersEqualityOnAFailure(t *testing.T) {
	invalid := compareInvalidFixture
	for name, before := range map[string]string{
		"renamed member": strings.Replace(compareParsedFixture, `"tasks":`, `"tasksX":`, 1),
		"empty object":   `{}`,
		"not json":       `x`,
		"null":           `null`,
		"unknown status": `{"status":"other"}`,
		"minimal parsed": `{"status":"parsed"}`,
		"trailing json":  invalid + `{}`,
		"duplicate key":  `{"status":"settings-invalid","status":"settings-invalid"}`,
		"over the bound": invalid + strings.Repeat(" ", 1048577-len(invalid)),
		"empty":          ``,
	} {
		for _, pair := range [][2]string{{before, invalid}, {invalid, before}} {
			if _, err := compose()(t.Context(), []byte(pair[0]), []byte(pair[1])); err == nil {
				t.Error(name, "answered")
			}
		}
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := compose()(cancelled, []byte(invalid), []byte(invalid)); err == nil {
		t.Error("a cancelled comparison answered")
	}
}
