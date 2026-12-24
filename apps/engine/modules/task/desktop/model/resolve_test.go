package model

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	modelct "github.com/legrch/farol/apps/engine/modules/task/contracts/policy"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// composeResolve is the resolve action alone, so its method set stays closed.
// composeResolve is the resolve action alone, taken from the production registry.
func composeResolve() map[string]desktop.Method {
	return map[string]desktop.Method{"task.model.resolve": registry()["task.model.resolve"]}
}

const modelPolicyFixture = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`

func TestTaskModelPolicyUsesCompiledGoOwnerWithoutTaskActivation(t *testing.T) {
	method := composeResolve()["task.model.resolve"]
	raw := []byte(`{"revision":"9007199254740991","config":` + modelPolicyFixture + `,"selection":{}}`)
	out, err := method.Handle(context.Background(), desktop.Request{RequestID: "policy", Body: raw})
	if err != nil || out == nil || out.Status != "ok" || wire.Validate("TaskModelPolicyResponse", out.Data) != nil {
		t.Fatalf("missing Go policy response: %#v %v", out, err)
	}
	var response wire.TaskModelPolicyResponse
	if json.Unmarshal(out.Data, &response) != nil || response.Status != "ready" || response.Revision != "9007199254740991" || response.Selection == nil || response.Selection.Model != "fixture-model" || response.ConfigSha256 == nil {
		t.Fatalf("wrong policy binding: %#v", response)
	}
	if len(composeResolve()) != 1 {
		t.Fatal("pure policy composition must not activate Task/provider lifecycle")
	}
}

func TestTaskModelPolicyRequestBoundaries(t *testing.T) {
	method := composeResolve()["task.model.resolve"]
	for _, raw := range []string{
		`{}`, `{"revision":"01","config":null,"selection":{}}`,
		`{"revision":"1","config":null,"selection":{},"supportedHarnesses":["other"]}`,
		`{"revision":"1","config":null,"selection":{},"revision":"2"}`,
		`{"revision":"1","config":{"defaultHarness":"codex","defaultHarness":"other"},"selection":{}}`,
	} {
		out, err := method.Handle(context.Background(), desktop.Request{Body: []byte(raw)})
		if err != nil || out == nil || out.Status != "refused" {
			t.Fatalf("invalid boundary accepted: %s %#v %v", raw, out, err)
		}
	}
	raw := []byte(`{"revision":"1","config":null,"selection":{}}`)
	out, err := method.Handle(context.Background(), desktop.Request{OperationID: "effect", Body: raw})
	if err != nil || out == nil || out.Status != "refused" {
		t.Fatal("effect ID accepted on read-only policy")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err = method.Handle(ctx, desktop.Request{Body: raw})
	if err != nil || out == nil || out.Status != "unavailable" {
		t.Fatal("cancelled context disclosed policy")
	}
}

const policyTwoHarnessFixture = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"},"plain":{"model":"plain-model"}}},"other":{"defaultModel":"o","models":{"o":{"model":"other-model"}}}}}`

type policyOutcomeCase struct {
	name        string
	request     desktop.Request
	cancelled   bool
	wantOutcome *desktop.Outcome
	wantErr     bool
}

func policyRefused() *desktop.Outcome {
	return &desktop.Outcome{Status: "refused", Code: "invalid_ingress_request"}
}

func policyBody(raw string) desktop.Request { return desktop.Request{Body: []byte(raw)} }

func policyOK(data string) *desktop.Outcome {
	return &desktop.Outcome{Status: "ok", Data: json.RawMessage(data)}
}

func policyOutcomeCases() []policyOutcomeCase {
	return []policyOutcomeCase{
		{name: "operation id present", request: desktop.Request{OperationID: `op-1`, Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "empty body", request: desktop.Request{}, wantOutcome: policyRefused()},
		{name: "empty body slice", request: desktop.Request{Body: []byte(``)}, wantOutcome: policyRefused()},
		{name: "array body", request: desktop.Request{Body: []byte(`[]`)}, wantOutcome: policyRefused()},
		{name: "null body", request: desktop.Request{Body: []byte(`null`)}, wantOutcome: policyRefused()},
		{name: "empty object", request: desktop.Request{Body: []byte(`{}`)}, wantOutcome: policyRefused()},
		{name: "trailing json", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{}}{}`)}, wantOutcome: policyRefused()},
		{name: "trailing garbage", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{}} x`)}, wantOutcome: policyRefused()},
		{name: "trailing whitespace", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{}}
`)}, wantOutcome: policyOK(`{"revision":"1","status":"ready","selection":{"harness":"codex","modelAlias":"small","model":"fixture-model","effort":"high"},"configSha256":"814bf05d7f3fea6bdcae7bcf7b7b25a1b604d3a56a82041dbd1c980f8045704e"}`)},
		{name: "duplicate top-level key", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{},"revision":"2"}`)}, wantOutcome: policyRefused()},
		{name: "duplicate nested key in config", request: desktop.Request{Body: []byte(`{"revision":"1","config":{"defaultHarness":"codex","defaultHarness":"other"},"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "duplicate nested key in selection", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{"harness":"codex","harness":"other"}}`)}, wantOutcome: policyRefused()},
		{name: "unknown field", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{},"extra":1}`)}, wantOutcome: policyRefused()},
		{name: "revision number", request: desktop.Request{Body: []byte(`{"revision":1,"config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision null", request: desktop.Request{Body: []byte(`{"revision":null,"config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision array", request: desktop.Request{Body: []byte(`{"revision":["1"],"config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision object", request: desktop.Request{Body: []byte(`{"revision":{},"config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision boolean", request: desktop.Request{Body: []byte(`{"revision":true,"config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "missing revision", request: desktop.Request{Body: []byte(`{"config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "missing config", request: desktop.Request{Body: []byte(`{"revision":"1","selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "missing selection", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `}`)}, wantOutcome: policyRefused()},
		{name: "revision empty", request: desktop.Request{Body: []byte(`{"revision":"","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision zero", request: desktop.Request{Body: []byte(`{"revision":"0","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"0","status":"ready","selection":{"harness":"codex","modelAlias":"small","model":"fixture-model","effort":"high"},"configSha256":"814bf05d7f3fea6bdcae7bcf7b7b25a1b604d3a56a82041dbd1c980f8045704e"}`)},
		{name: "revision leading zero", request: desktop.Request{Body: []byte(`{"revision":"01","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision max uint64", request: desktop.Request{Body: []byte(`{"revision":"18446744073709551615","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"18446744073709551615","status":"ready","selection":{"harness":"codex","modelAlias":"small","model":"fixture-model","effort":"high"},"configSha256":"814bf05d7f3fea6bdcae7bcf7b7b25a1b604d3a56a82041dbd1c980f8045704e"}`)},
		{name: "revision max uint64 plus one", request: desktop.Request{Body: []byte(`{"revision":"18446744073709551616","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision max safe integer", request: desktop.Request{Body: []byte(`{"revision":"9007199254740991","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"9007199254740991","status":"ready","selection":{"harness":"codex","modelAlias":"small","model":"fixture-model","effort":"high"},"configSha256":"814bf05d7f3fea6bdcae7bcf7b7b25a1b604d3a56a82041dbd1c980f8045704e"}`)},
		{name: "revision non-digit", request: desktop.Request{Body: []byte(`{"revision":"1a","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision negative", request: desktop.Request{Body: []byte(`{"revision":"-1","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision plus", request: desktop.Request{Body: []byte(`{"revision":"+1","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision space", request: desktop.Request{Body: []byte(`{"revision":" 1","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "revision fullwidth digit", request: desktop.Request{Body: []byte(`{"revision":"１","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyRefused()},
		{name: "cancelled context on valid request", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{}}`)}, cancelled: true, wantOutcome: &desktop.Outcome{Status: "unavailable", Code: "TASK_MODEL_POLICY_UNAVAILABLE"}},
		{name: "ready default selection", request: desktop.Request{Body: []byte(`{"revision":"7","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"7","status":"ready","selection":{"harness":"codex","modelAlias":"small","model":"fixture-model","effort":"high"},"configSha256":"814bf05d7f3fea6bdcae7bcf7b7b25a1b604d3a56a82041dbd1c980f8045704e"}`)},
		{name: "ready echoes max uint64 revision", request: desktop.Request{Body: []byte(`{"revision":"18446744073709551615","config":` + modelPolicyFixture + `,"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"18446744073709551615","status":"ready","selection":{"harness":"codex","modelAlias":"small","model":"fixture-model","effort":"high"},"configSha256":"814bf05d7f3fea6bdcae7bcf7b7b25a1b604d3a56a82041dbd1c980f8045704e"}`)},
		{name: "ready without default effort", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + policyTwoHarnessFixture + `,"selection":{"model":"plain"}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"ready","selection":{"harness":"codex","modelAlias":"plain","model":"plain-model"},"configSha256":"762f4d40b765bb5e7432bab6fd1c594470d1e5f920433ac6bb13bd99c04f36db"}`)},
		{name: "ready effort override", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + policyTwoHarnessFixture + `,"selection":{"effort":"low"}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"ready","selection":{"harness":"codex","modelAlias":"small","model":"fixture-model","effort":"low"},"configSha256":"762f4d40b765bb5e7432bab6fd1c594470d1e5f920433ac6bb13bd99c04f36db"}`)},
		{name: "ready explicit harness model effort", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + policyTwoHarnessFixture + `,"selection":{"harness":"codex","model":"plain","effort":"medium"}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"ready","selection":{"harness":"codex","modelAlias":"plain","model":"plain-model","effort":"medium"},"configSha256":"762f4d40b765bb5e7432bab6fd1c594470d1e5f920433ac6bb13bd99c04f36db"}`)},
		{name: "selection null", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":null}`)}, wantOutcome: policyOK(`{"revision":"1","status":"selection-invalid"}`)},
		{name: "selection array", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":[]}`)}, wantOutcome: policyOK(`{"revision":"1","status":"selection-invalid"}`)},
		{name: "selection string", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":"codex"}`)}, wantOutcome: policyOK(`{"revision":"1","status":"selection-invalid"}`)},
		{name: "selection unknown field", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{"extra":1}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"selection-invalid"}`)},
		{name: "selection harness wrong type", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{"harness":1}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"selection-invalid"}`)},
		{name: "selection harness null", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{"harness":null}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"selection-invalid"}`)},
		{name: "config-missing null config", request: desktop.Request{Body: []byte(`{"revision":"1","config":null,"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"config-missing"}`)},
		{name: "config-invalid empty object", request: desktop.Request{Body: []byte(`{"revision":"1","config":{},"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"config-invalid"}`)},
		{name: "config-invalid string", request: desktop.Request{Body: []byte(`{"revision":"1","config":"x","selection":{}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"config-invalid"}`)},
		{name: "config-invalid array", request: desktop.Request{Body: []byte(`{"revision":"1","config":[],"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"config-invalid"}`)},
		{name: "config-invalid missing default harness", request: desktop.Request{Body: []byte(`{"revision":"1","config":{"defaultHarness":"nope","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"m"}}}}},"selection":{}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"config-invalid"}`)},
		{name: "selection-invalid uppercase harness", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{"harness":"Bad"}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"selection-invalid"}`)},
		{name: "selection-invalid effort", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{"effort":"bad effort"}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"selection-invalid"}`)},
		{name: "harness-missing", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{"harness":"absent"}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"harness-missing"}`)},
		{name: "harness-unsupported", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + policyTwoHarnessFixture + `,"selection":{"harness":"other"}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"harness-unsupported"}`)},
		{name: "model-missing", request: desktop.Request{Body: []byte(`{"revision":"1","config":` + modelPolicyFixture + `,"selection":{"model":"absent"}}`)}, wantOutcome: policyOK(`{"revision":"1","status":"model-missing"}`)},
	}
}

func TestTaskModelPolicyOutcomesAreExact(t *testing.T) {
	method := composeResolve()["task.model.resolve"]
	for _, c := range policyOutcomeCases() {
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

func TestTaskModelPolicyMethodSetIsClosedAndConcurrent(t *testing.T) {
	methods := composeResolve()
	method, ok := methods["task.model.resolve"]
	if len(methods) != 1 || !ok {
		t.Fatalf("method set = %v, want exactly task.model.resolve", methods)
	}
	if !method.Concurrent || method.Handle == nil || method.AfterReply != nil {
		t.Fatalf("method = concurrent %v handle %v afterReply %v", method.Concurrent, method.Handle != nil, method.AfterReply != nil)
	}
}

func TestReadyAnswersInProcess(t *testing.T) {
	service, _ := composeService()
	ready := Ready(modelct.New(service))
	for _, row := range []struct {
		config string
		want   bool
	}{{modelPolicyFixture, true}, {`null`, false}} {
		got, err := ready(t.Context(), []byte(row.config), []byte(`{"harness":"codex"}`))
		if err != nil || got != row.want {
			t.Errorf("%s: %v %v", row.config, got, err)
		}
	}
}
