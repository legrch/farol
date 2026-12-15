package settings

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	taskport "github.com/legrch/farol/modules/task/app/port"
	settingsapp "github.com/legrch/farol/modules/task/app/services/currentsettings"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
	contract "github.com/legrch/farol/modules/task/contracts/currentsettings"
	settingsnative "github.com/legrch/farol/modules/task/infra/currentsettings"
	modelnative "github.com/legrch/farol/modules/task/infra/modelpolicy"
	"github.com/legrch/farol/transport/desktop"
)

// policyIdentity is this test's copy of boot's taskSettingsIdentity: the adapter
// cannot import boot. boot pins the original for every kind, so the copy
// cannot drift silently.
type policyIdentity struct{ policy *modelapp.Service }

func (a policyIdentity) IdentifyTaskPolicy(raw []byte) (taskport.TaskSettingsPolicyIdentity, error) {
	identity := a.policy.Identity(raw)
	var kind taskport.TaskSettingsPolicyKind
	switch identity.Status {
	case modelapp.Ready:
		kind = taskport.TaskSettingsPolicyValid
	case modelapp.ConfigMissing:
		kind = taskport.TaskSettingsPolicyMissing
	case modelapp.ConfigInvalid:
		kind = taskport.TaskSettingsPolicyInvalid
	default:
		return taskport.TaskSettingsPolicyIdentity{}, errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")
	}
	return taskport.TaskSettingsPolicyIdentity{Kind: kind, SHA256: identity.ConfigSHA256}, nil
}

// compose builds the real decoder, model-policy service and comparison service
// exactly as boot does.
func compose() map[string]desktop.Method {
	policy := modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
	return Methods(contract.New(settingsapp.New(settingsnative.JSONDecoder{}, policyIdentity{policy})))
}

func TestTaskCurrentSettingsComparisonWithoutTaskActivation(t *testing.T) {
	methods := compose()
	method := methods["task.settings.compare"]
	body, err := json.Marshal(wire.TaskCurrentSettingsCompareRequest{BeforeRevision: "9007199254740991", CandidateRevision: "0", Before: `{"status":"settings-invalid"}`, Candidate: `{"status":"settings-invalid"}`})
	if err != nil {
		t.Fatal(err)
	}
	out, err := method.Handle(context.Background(), desktop.Request{RequestID: "compare", Body: body})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("TaskCurrentSettingsCompareResponse", out.Data) != nil {
		t.Fatalf("missing comparison: %#v %v", out, err)
	}
	var response wire.TaskCurrentSettingsCompareResponse
	if json.Unmarshal(out.Data, &response) != nil || response.Changed || response.BeforeRevision != "9007199254740991" || response.CandidateRevision != "0" || len(methods) != 1 {
		t.Fatalf("crossed comparison or unexpected activation: %#v", response)
	}
}

func TestTaskCurrentSettingsComparisonRefusesMalformedRead(t *testing.T) {
	method := compose()["task.settings.compare"]
	for _, data := range []string{
		`{}`, `{"beforeRevision":"01","candidateRevision":"2","before":"{}","candidate":"{}"}`,
		`{"beforeRevision":"1","candidateRevision":"2","before":"{}","candidate":"{}","changed":false}`,
		`{"beforeRevision":"1","candidateRevision":"2","before":"{}","candidate":"{}","beforeRevision":"3"}`,
	} {
		out, err := method.Handle(context.Background(), desktop.Request{Body: []byte(data)})
		if err != nil || out == nil || out.Status != "refused" {
			t.Fatalf("malformed read accepted: %s %#v %v", data, out, err)
		}
	}
	data := []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{}","candidate":"{}"}`)
	for _, request := range []desktop.Request{{OperationID: "effect", Body: data}} {
		out, err := method.Handle(context.Background(), request)
		if err != nil || out == nil || out.Status != "refused" {
			t.Fatal("effect identifier accepted")
		}
	}
	out, err := method.Handle(context.Background(), desktop.Request{Body: data})
	if err != nil || out == nil || out.Status != "unavailable" {
		t.Fatal("malformed inner facts treated as equal")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err = method.Handle(ctx, desktop.Request{Body: data})
	if err != nil || out == nil || out.Status != "unavailable" {
		t.Fatal("canceled comparison returned a decision")
	}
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

type compareOutcomeCase struct {
	name        string
	request     desktop.Request
	cancelled   bool
	wantOutcome *desktop.Outcome
	wantErr     bool
}

func compareRefused() *desktop.Outcome {
	return &desktop.Outcome{Status: "refused", Code: "invalid_ingress_request"}
}

func compareOK(data string) *desktop.Outcome {
	return &desktop.Outcome{Status: "ok", Data: json.RawMessage(data)}
}

func compareUnavailable() *desktop.Outcome {
	return &desktop.Outcome{Status: "unavailable", Code: "TASK_CURRENT_SETTINGS_UNAVAILABLE"}
}

// compareRequest encodes the two snapshots as JSON strings, as the wire does.
func compareRequest(beforeRevision, candidateRevision, before, candidate string) desktop.Request {
	b, _ := json.Marshal(before)
	c, _ := json.Marshal(candidate)
	return desktop.Request{Body: []byte(`{"beforeRevision":"` + beforeRevision + `","candidateRevision":"` + candidateRevision + `","before":` + string(b) + `,"candidate":` + string(c) + `}`)}
}

func compareOutcomeCases() []compareOutcomeCase {
	return []compareOutcomeCase{
		{name: "operation id present", request: desktop.Request{OperationID: "op-1", Body: compareRequest("1", "2", compareInvalidFixture, compareInvalidFixture).Body}, wantOutcome: compareRefused()},
		{name: "empty body", request: desktop.Request{}, wantOutcome: compareRefused()},
		{name: "empty body slice", request: desktop.Request{Body: []byte(``)}, wantOutcome: compareRefused()},
		{name: "array body", request: desktop.Request{Body: []byte(`[]`)}, wantOutcome: compareRefused()},
		{name: "null body", request: desktop.Request{Body: []byte(`null`)}, wantOutcome: compareRefused()},
		{name: "empty object", request: desktop.Request{Body: []byte(`{}`)}, wantOutcome: compareRefused()},
		{name: "trailing json", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}{}`)}, wantOutcome: compareRefused()},
		{name: "trailing garbage", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"} x`)}, wantOutcome: compareRefused()},
		{name: "trailing whitespace", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}
`)}, wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"2","changed":false}`)},
		{name: "duplicate top-level key", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{}","candidate":"{}","beforeRevision":"3"}`)}, wantOutcome: compareRefused()},
		{name: "duplicate candidate key", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{}","candidate":"{}","candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "unknown field", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{}","candidate":"{}","changed":false}`)}, wantOutcome: compareRefused()},
		{name: "before number", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":1,"candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "before object", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":{},"candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "before null", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":null,"candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "candidate array", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{}","candidate":[]}`)}, wantOutcome: compareRefused()},
		{name: "beforeRevision number", request: desktop.Request{Body: []byte(`{"beforeRevision":1,"candidateRevision":"2","before":"{}","candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "candidateRevision null", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":null,"before":"{}","candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "missing beforeRevision", request: desktop.Request{Body: []byte(`{"candidateRevision":"2","before":"{}","candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "missing candidateRevision", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","before":"{}","candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "missing before", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "missing candidate", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "before empty string", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"","candidate":"{}"}`)}, wantOutcome: compareRefused()},
		{name: "candidate empty string", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"2","before":"{}","candidate":""}`)}, wantOutcome: compareRefused()},
		{name: "beforeRevision empty", request: desktop.Request{Body: []byte(`{"beforeRevision":"","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "candidateRevision empty", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "beforeRevision zero", request: desktop.Request{Body: []byte(`{"beforeRevision":"0","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareOK(`{"beforeRevision":"0","candidateRevision":"2","changed":false}`)},
		{name: "candidateRevision zero", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"0","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"0","changed":false}`)},
		{name: "beforeRevision leading zero", request: desktop.Request{Body: []byte(`{"beforeRevision":"01","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "candidateRevision leading zero", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"01","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "beforeRevision max uint64", request: desktop.Request{Body: []byte(`{"beforeRevision":"18446744073709551615","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareOK(`{"beforeRevision":"18446744073709551615","candidateRevision":"2","changed":false}`)},
		{name: "candidateRevision max uint64", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"18446744073709551615","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"18446744073709551615","changed":false}`)},
		{name: "beforeRevision max uint64 plus one", request: desktop.Request{Body: []byte(`{"beforeRevision":"18446744073709551616","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "candidateRevision max uint64 plus one", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"18446744073709551616","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "beforeRevision non-digit", request: desktop.Request{Body: []byte(`{"beforeRevision":"1a","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "candidateRevision non-digit", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"1a","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "beforeRevision negative", request: desktop.Request{Body: []byte(`{"beforeRevision":"-1","candidateRevision":"2","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "candidateRevision negative", request: desktop.Request{Body: []byte(`{"beforeRevision":"1","candidateRevision":"-1","before":"{\"status\":\"settings-invalid\"}","candidate":"{\"status\":\"settings-invalid\"}"}`)}, wantOutcome: compareRefused()},
		{name: "revisions echoed and distinct on equal invalid settings", request: compareRequest("7", "9", compareInvalidFixture, compareInvalidFixture), wantOutcome: compareOK(`{"beforeRevision":"7","candidateRevision":"9","changed":false}`)},
		{name: "revisions echoed on max uint64 and zero", request: compareRequest("18446744073709551615", "0", compareInvalidFixture, compareInvalidFixture), wantOutcome: compareOK(`{"beforeRevision":"18446744073709551615","candidateRevision":"0","changed":false}`)},
		{name: "equal parsed settings", request: compareRequest("1", "2", compareParsedFixture, compareParsedFixture), wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"2","changed":false}`)},
		{name: "changed parsed settings", request: compareRequest("1", "2", compareParsedFixture, compareChangedFixture), wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"2","changed":true}`)},
		{name: "changed parsed settings reversed", request: compareRequest("2", "1", compareChangedFixture, compareParsedFixture), wantOutcome: compareOK(`{"beforeRevision":"2","candidateRevision":"1","changed":true}`)},
		{name: "same revisions changed settings", request: compareRequest("5", "5", compareParsedFixture, compareChangedFixture), wantOutcome: compareOK(`{"beforeRevision":"5","candidateRevision":"5","changed":true}`)},
		{name: "invalid versus parsed", request: compareRequest("1", "2", compareInvalidFixture, compareParsedFixture), wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"2","changed":true}`)},
		{name: "parsed versus invalid", request: compareRequest("1", "2", compareParsedFixture, compareInvalidFixture), wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"2","changed":true}`)},
		{name: "whitespace-only difference is equal", request: compareRequest("1", "2", compareParsedFixture, strings.ReplaceAll(compareParsedFixture, "\n", "")), wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"2","changed":false}`)},
		{name: "invalid with extra whitespace is equal", request: compareRequest("1", "2", compareInvalidFixture, " "+compareInvalidFixture+" "), wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"2","changed":false}`)},
		{name: "parsed with tasks key renamed", request: compareRequest("1", "2", compareParsedFixture, strings.Replace(compareParsedFixture, `"tasks":`, `"tasksX":`, 1)), wantOutcome: compareUnavailable()},
		{name: "before is empty object", request: compareRequest("1", "2", `{}`, compareInvalidFixture), wantOutcome: compareUnavailable()},
		{name: "candidate is empty object", request: compareRequest("1", "2", compareInvalidFixture, `{}`), wantOutcome: compareUnavailable()},
		{name: "both empty objects", request: compareRequest("1", "2", `{}`, `{}`), wantOutcome: compareUnavailable()},
		{name: "before not json", request: compareRequest("1", "2", `x`, compareInvalidFixture), wantOutcome: compareUnavailable()},
		{name: "before json null", request: compareRequest("1", "2", `null`, compareInvalidFixture), wantOutcome: compareUnavailable()},
		{name: "before unknown status", request: compareRequest("1", "2", `{"status":"other"}`, compareInvalidFixture), wantOutcome: compareUnavailable()},
		{name: "before parsed minimal", request: compareRequest("1", "2", `{"status":"parsed"}`, compareInvalidFixture), wantOutcome: compareUnavailable()},
		{name: "before trailing json", request: compareRequest("1", "2", compareInvalidFixture+`{}`, compareInvalidFixture), wantOutcome: compareUnavailable()},
		{name: "before duplicate key", request: compareRequest("1", "2", `{"status":"settings-invalid","status":"settings-invalid"}`, compareInvalidFixture), wantOutcome: compareUnavailable()},
		{name: "before 1 MiB exact", request: compareRequest("1", "2", compareInvalidFixture+strings.Repeat(" ", 1048576-len(compareInvalidFixture)), compareInvalidFixture), wantOutcome: compareOK(`{"beforeRevision":"1","candidateRevision":"2","changed":false}`)},
		{name: "before 1 MiB plus one", request: compareRequest("1", "2", compareInvalidFixture+strings.Repeat(" ", 1048577-len(compareInvalidFixture)), compareInvalidFixture), wantOutcome: compareRefused()},
		{name: "candidate 1 MiB plus one", request: compareRequest("1", "2", compareInvalidFixture, compareInvalidFixture+strings.Repeat(" ", 1048577-len(compareInvalidFixture))), wantOutcome: compareRefused()},
		{name: "cancelled context on valid request", request: compareRequest("1", "2", compareInvalidFixture, compareInvalidFixture), cancelled: true, wantOutcome: compareUnavailable()},
	}
}

func TestTaskCurrentSettingsOutcomesAreExact(t *testing.T) {
	method := compose()["task.settings.compare"]
	for _, c := range compareOutcomeCases() {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			if c.cancelled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			out, err := method.Handle(ctx, c.request)
			if (err != nil) != c.wantErr {
				t.Fatalf("error = %v, want error %v", err, c.wantErr)
			}
			if !reflect.DeepEqual(out, c.wantOutcome) {
				t.Fatalf("outcome = %#v, want %#v", out, c.wantOutcome)
			}
		})
	}
}

func TestTaskCurrentSettingsMethodSetIsClosedAndConcurrent(t *testing.T) {
	methods := compose()
	method, ok := methods["task.settings.compare"]
	if len(methods) != 1 || !ok {
		t.Fatalf("method set = %v, want exactly task.settings.compare", methods)
	}
	if !method.Concurrent || method.Handle == nil || method.AfterReply != nil {
		t.Fatalf("method = concurrent %v handle %v afterReply %v", method.Concurrent, method.Handle != nil, method.AfterReply != nil)
	}
}
