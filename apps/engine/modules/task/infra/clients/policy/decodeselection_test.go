package policy_test

import (
	"fmt"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

func TestOwnerConfigSourceVectors(t *testing.T) {
	// Verbatim values from tests/fixtures/task-policy.ts; no TS runtime is used.
	const owner = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"luna","models":{"luna":{"model":"gpt-6-luna","defaultEffort":"medium"},"sol":{"model":"gpt-6-sol","defaultEffort":"high"},"simple":{"model":"fixture-no-effort"}}}}}`
	s := policycap.New(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: []string{"codex"},
	})
	for _, tc := range []struct {
		request string
		alias   string
		model   string
		effort  string
	}{
		{`{}`, "luna", "gpt-6-luna", "medium"},
		{`{"model":"sol","effort":"xhigh"}`, "sol", "gpt-6-sol", "xhigh"},
		{`{"model":"sol"}`, "sol", "gpt-6-sol", "high"},
		{`{"model":"simple"}`, "simple", "fixture-no-effort", ""},
	} {
		r := resolved(s, []byte(owner), []byte(tc.request))
		if r.Status != policy.Ready || r.Selection.Harness != "codex" || r.Selection.ModelAlias != tc.alias || r.Selection.Model != tc.model || (r.Selection.Effort == nil) != (tc.effort == "") {
			t.Fatal(r)
		}
		if tc.effort != "" && *r.Selection.Effort != tc.effort {
			t.Fatal(r)
		}
	}
	for _, tc := range []struct {
		request string
		want    policy.Status
	}{
		{`{"harness":"unknown"}`, policy.HarnessMissing},
		{`{"model":"unknown"}`, policy.ModelMissing},
		{`{"effort":""}`, policy.SelectionInvalid},
		{`{"harness":"constructor"}`, policy.HarnessMissing},
		{`{"model":"constructor"}`, policy.ModelMissing},
	} {
		if r := resolved(s, []byte(owner), []byte(tc.request)); r.Status != tc.want {
			t.Fatal(r)
		}
	}
	if r := resolved(s, nil, []byte(`{}`)); r.Status != policy.ConfigMissing {
		t.Fatal(r)
	}
	const controlled = `{"defaultHarness":"browser","harnesses":{"browser":{"defaultModel":"chatgpt","models":{"chatgpt":{"model":"controlled-model","defaultEffort":"low"}}}}}`
	const identity = `["farol-task-policy/1","browser",[["browser","chatgpt",[["chatgpt","controlled-model","low"]]]]]`
	r := resolved(policycap.New(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: []string{"browser"},
	}), []byte(controlled), []byte(`{}`))
	if r.Status != policy.Ready || r.ConfigSHA256 != sum(identity) || r.ConfigSHA256 != "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e" {
		t.Fatalf("controlled source vector: %+v", r)
	}
}

func TestStrictSelectionJSON(t *testing.T) {
	for _, raw := range []string{
		`{"unknown":"x"}`, `{"Harness":"browser"}`, `{"harness":null}`, `{"model":null}`, `{"effort":null}`,
		`{"effort":1}`, `{"effort":true}`, `{"model":{}}`, `{"model":[]}`,
		`{"effort":"low","effort":"high"}`, `{"effort":"low","\u0065ffort":"high"}`,
		`{"effort":"\ud800"}`, `{"effort":"\udc00"}`, `{"effort":"\ud800x"}`, `{"effort":"\ud800\u0041"}`,
		"{\"effort\":\"\xff\"}", `{`, `{} {}`, `{"effort":"low",}`,
	} {
		t.Run(fmt.Sprintf("%q", raw), func(t *testing.T) {
			if _, err := (policyclient.JSONDecoder{}).DecodeSelection([]byte(raw)); err == nil {
				t.Fatal("invalid request decoded")
			}
			if r := resolved(service(), []byte(defaultPolicy), []byte(raw)); r.Status != policy.SelectionInvalid {
				t.Fatal(r)
			}
		})
	}
	// Well-formed surrogate pairs decode faithfully, then fail ASCII policy.
	request, err := (policyclient.JSONDecoder{}).DecodeSelection([]byte(`{"effort":"\ud83d\ude00"}`))
	if err != nil || request.Effort == nil || *request.Effort != "😀" {
		t.Fatalf("paired Unicode: %+v, %v", request, err)
	}
	if r := resolved(service(), []byte(defaultPolicy), []byte(`{"effort":"\ud83d\ude00"}`)); r.Status != policy.SelectionInvalid {
		t.Fatal(r)
	}
	// Escaped backslashes are literal characters, not malformed Unicode escapes.
	if _, err := (policyclient.JSONDecoder{}).DecodeSelection([]byte(`{"effort":"\\ud800"}`)); err != nil {
		t.Fatal(err)
	}
}
