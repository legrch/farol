package policy_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

var _ client.TaskModelPolicyDecoder = policyclient.JSONDecoder{}
var _ client.TaskModelPolicyDigester = policyclient.SHA256Digester{}

// Static fixtures derive from apps/desktop/bridge/task/settings.ts and the independent Chat
// golden vector. They prove local policy compatibility, not live execution.
const defaultPolicy = `{"defaultHarness":"browser","harnesses":{"future":{"defaultModel":"small","models":{"small":{"model":"fixture/future"}}},"browser":{"defaultModel":"small","models":{"wide":{"model":"fixture/wide","defaultEffort":"high"},"small":{"model":"fixture/small","defaultEffort":"medium"},"plain":{"model":"fixture/no-effort"}}}}}`
const reordered = ` { "harnesses": { "browser": { "models": { "plain": {"model":"fixture/no-effort"}, "small":{"defaultEffort":"medium","model":"fixture/small"},"wide":{"defaultEffort":"high","model":"fixture/wide"}}, "defaultModel":"small"}, "future":{"models":{"small":{"model":"fixture/future"}},"defaultModel":"small"}}, "defaultHarness":"browser"} `
const canonical = `["farol-task-policy/1","browser",[["browser","small",[["plain","fixture/no-effort",null],["small","fixture/small","medium"],["wide","fixture/wide","high"]]],["future","small",[["small","fixture/future",null]]]]]`
const goldenSHA256 = "5d867c69e7c53e6d7990743608cf091b905492879ff70b818c6c055fa32784be"

// sum is the identity that exactly these canonical bytes have.
func sum(canonical string) string {
	digest := sha256.Sum256([]byte(canonical))
	return hex.EncodeToString(digest[:])
}

func service() *policycap.Capability {
	return policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"browser"}})
}

func resolved(s *policycap.Capability, config, selection []byte) policy.Resolution {
	out, err := s.Resolve(context.Background(), config, selection)
	if err != nil {
		panic(err)
	}
	return out
}

func TestOwnerConfigSourceVectors(t *testing.T) {
	// Verbatim values from tests/fixtures/task-policy.ts; no TS runtime is used.
	const owner = `{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"luna","models":{"luna":{"model":"gpt-6-luna","defaultEffort":"medium"},"sol":{"model":"gpt-6-sol","defaultEffort":"high"},"simple":{"model":"fixture-no-effort"}}}}}`
	s := policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"codex"}})
	for _, tc := range []struct{ request, alias, model, effort string }{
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
	r := resolved(policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"browser"}}), []byte(controlled), []byte(`{}`))
	if r.Status != policy.Ready || r.ConfigSHA256 != sum(identity) || r.ConfigSHA256 != "5bf5b497b199cfac19cccadec8ca426f7da9cbbe97b96eeec15364b138809e3e" {
		t.Fatalf("controlled source vector: %+v", r)
	}
}

func TestCanonicalIdentityGolden(t *testing.T) {
	for _, raw := range []string{defaultPolicy, reordered} {
		s := policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"browser"}})
		for _, request := range []string{`{}`, `{"model":"wide","effort":"max"}`, `{"model":"plain"}`} {
			r := resolved(s, []byte(raw), []byte(request))
			if r.Status != policy.Ready || r.ConfigSHA256 != goldenSHA256 || r.ConfigSHA256 != sum(canonical) {
				t.Fatalf("golden mismatch: %+v", r)
			}
		}
	}
	for _, replacement := range []struct{ from, to string }{
		{"fixture/future", "fixture/changed"},
		{`"model":"fixture/future"`, `"model":"fixture/future","defaultEffort":"future"`},
		{`"defaultHarness":"browser"`, `"defaultHarness":"future"`},
		{`"wide":{"model":"fixture/wide","defaultEffort":"high"}`, `"wide":{"model":"fixture/wide","defaultEffort":"high"},"extra":{"model":"fixture/extra"}`},
		{`"defaultModel":"small","models":{"wide"`, `"defaultModel":"plain","models":{"wide"`},
	} {
		r := resolved(service(), []byte(strings.Replace(defaultPolicy, replacement.from, replacement.to, 1)), []byte(`{"harness":"browser"}`))
		if r.Status != policy.Ready || r.ConfigSHA256 == goldenSHA256 {
			t.Fatalf("policy edit lost: %+v", r)
		}
	}
}

func TestDecoderMissingAndRequestObjects(t *testing.T) {
	d := policyclient.JSONDecoder{}
	for _, raw := range [][]byte{nil, {}, []byte("null"), []byte(" \nnull\t ")} {
		p, err := d.DecodePolicy(raw)
		if err != nil || p != nil {
			t.Fatalf("missing = %+v, %v", p, err)
		}
	}
	for _, raw := range []string{"", " ", "null", "[]", "true", "1", `"object"`} {
		if _, err := d.DecodeSelection([]byte(raw)); err == nil {
			t.Errorf("accepted request %q", raw)
		}
	}
	if _, err := d.DecodeSelection([]byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DecodePolicy([]byte(" ")); err == nil {
		t.Fatal("whitespace is malformed, not missing")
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

func TestStrictPolicyJSON(t *testing.T) {
	for _, raw := range []string{
		`{}`, `[]`, `0`, `false`, `"policy"`, `{`, `null {}`,
		strings.Replace(defaultPolicy, `"defaultHarness":"browser"`, `"defaultHarness":"browser","extra":"x"`, 1),
		strings.Replace(defaultPolicy, `"defaultModel":"small"`, `"defaultModel":"small","extra":"x"`, 1),
		strings.Replace(defaultPolicy, `"model":"fixture/future"`, `"model":"fixture/future","extra":"x"`, 1),
		strings.Replace(defaultPolicy, `"defaultHarness":"browser"`, `"DefaultHarness":"browser"`, 1),
		strings.Replace(defaultPolicy, `"defaultHarness":"browser"`, `"defaultHarness":"browser","defaultHarness":"browser"`, 1),
		strings.Replace(defaultPolicy, `"models":{"small":{"model":"fixture/future"}}`, `"models":{"small":{"model":"fixture/future"},"small":{"model":"fixture/other"}}`, 1),
		strings.Replace(defaultPolicy, `"defaultModel":"small"`, `"defaultModel":"small","defaultModel":"small"`, 1),
		strings.Replace(defaultPolicy, `"model":"fixture/future"`, `"model":"fixture/future","model":"fixture/other"`, 1),
		strings.Replace(defaultPolicy, `"model":"fixture/future"`, `"model":null`, 1),
		strings.Replace(defaultPolicy, `"model":"fixture/future"`, `"model":42`, 1),
		strings.Replace(defaultPolicy, `"model":"fixture/future"`, `"model":"\ud800"`, 1),
		strings.Replace(defaultPolicy, `"defaultEffort":"high"`, `"defaultEffort":null`, 1),
		strings.Replace(defaultPolicy, `"defaultEffort":"high"`, `"defaultEffort":false`, 1),
		strings.Replace(defaultPolicy, `"harnesses":{`, `"harnesses":null,"extra":{`, 1),
		`{"defaultHarness":"browser","harnesses":{"browser":{"defaultModel":"small","models":{"small":{"model":{"deep":{"too":{"far":"x"}}}}}}}}`,
	} {
		t.Run(fmt.Sprintf("%q", raw), func(t *testing.T) {
			if _, err := (policyclient.JSONDecoder{}).DecodePolicy([]byte(raw)); err == nil {
				t.Fatal("invalid policy decoded")
			}
			if r := resolved(service(), []byte(raw), []byte(`{}`)); r.Status != policy.ConfigInvalid {
				t.Fatal(r)
			}
		})
	}
}

func TestWireSemanticRefusals(t *testing.T) {
	for _, raw := range []string{
		strings.Replace(defaultPolicy, `"defaultHarness":"browser"`, `"defaultHarness":"missing"`, 1),
		strings.Replace(defaultPolicy, `"defaultEffort":"high"`, `"defaultEffort":""`, 1),
		strings.Replace(defaultPolicy, `"model":"fixture/future"`, `"model":""`, 1),
		strings.Replace(defaultPolicy, `"defaultModel":"small"`, `"defaultModel":"missing"`, 1),
		strings.Replace(defaultPolicy, `"future":{`, `"Bad":{`, 1),
		strings.Replace(defaultPolicy, `"small":{"model":"fixture/future"}`, `"__proto__":{"model":"fixture/future"}`, 1),
	} {
		if r := resolved(service(), []byte(raw), []byte(`{}`)); r.Status != policy.ConfigInvalid {
			t.Fatalf("accepted %s: %+v", raw, r)
		}
	}
	for _, raw := range []string{`{"harness":""}`, `{"model":""}`, `{"effort":""}`, `{"model":"toString"}`, `{"model":"__proto__"}`} {
		if r := resolved(service(), []byte(defaultPolicy), []byte(raw)); r.Status != policy.SelectionInvalid {
			t.Fatal(r)
		}
	}
	for _, name := range []string{"constructor", "tostring", "hasownproperty"} {
		own := fmt.Sprintf(`{"defaultHarness":%q,"harnesses":{%q:{"defaultModel":%q,"models":{%q:{"model":"fixture/own"}}}}}`, name, name, name, name)
		s := policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{name}})
		if r := resolved(s, []byte(own), []byte(`{}`)); r.Status != policy.Ready || r.Selection.Harness != name || r.Selection.ModelAlias != name {
			t.Fatal(r)
		}
		if r := resolved(service(), []byte(defaultPolicy), []byte(fmt.Sprintf(`{"harness":%q}`, name))); r.Status != policy.HarnessMissing {
			t.Fatal(r)
		}
	}
}

func TestWirePolicyCounts(t *testing.T) {
	for _, tc := range []struct {
		harnesses, models int
		want              policy.Status
	}{
		{1, 1, policy.Ready}, {16, 64, policy.Ready},
		{0, 1, policy.ConfigInvalid}, {17, 1, policy.ConfigInvalid},
		{1, 0, policy.ConfigInvalid}, {1, 65, policy.ConfigInvalid},
	} {
		models := make([]string, tc.models)
		for i := range models {
			models[i] = fmt.Sprintf(`"m%d":{"model":"fixture/m"}`, i)
		}
		harnesses := make([]string, tc.harnesses)
		for i := range harnesses {
			harnesses[i] = fmt.Sprintf(`"h%d":{"defaultModel":"m0","models":{%s}}`, i, strings.Join(models, ","))
		}
		raw := fmt.Sprintf(`{"defaultHarness":"h0","harnesses":{%s}}`, strings.Join(harnesses, ","))
		s := policycap.New(policycap.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"h0"}})
		if r := resolved(s, []byte(raw), []byte(`{}`)); r.Status != tc.want {
			t.Fatalf("counts %d/%d: %+v", tc.harnesses, tc.models, r)
		}
	}
}

func TestRawWhitespaceBounds(t *testing.T) {
	s := service()
	exactPolicy := defaultPolicy + strings.Repeat(" ", policy.MaxPolicyBytes-len(defaultPolicy))
	exactRequest := `{}` + strings.Repeat(" ", policy.MaxSelectionBytes-2)
	if r := resolved(s, []byte(exactPolicy), []byte(exactRequest)); r.Status != policy.Ready {
		t.Fatal(r)
	}
	if r := resolved(s, []byte(exactPolicy+" "), []byte(`{}`)); r.Status != policy.ConfigInvalid {
		t.Fatal(r)
	}
	if r := resolved(s, []byte(defaultPolicy), []byte(exactRequest+" ")); r.Status != policy.SelectionInvalid {
		t.Fatal(r)
	}
	if _, err := (policyclient.JSONDecoder{}).DecodePolicy([]byte(exactPolicy + " ")); err == nil {
		t.Fatal("decoder policy bound bypassed")
	}
	if _, err := (policyclient.JSONDecoder{}).DecodeSelection([]byte(exactRequest + " ")); err == nil {
		t.Fatal("decoder request bound bypassed")
	}
}

func TestNativeAdaptersConcurrentAndIndependent(t *testing.T) {
	s := service()
	config := []byte(defaultPolicy)
	request := []byte(`{"effort":"future"}`)
	first := resolved(s, config, request)
	for i := range config {
		config[i] = ' '
	}
	for i := range request {
		request[i] = ' '
	}
	if first.Status != policy.Ready || *first.Selection.Effort != "future" || first.ConfigSHA256 != goldenSHA256 {
		t.Fatal(first)
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for range 20 {
				r := resolved(s, []byte(defaultPolicy), []byte(`{}`))
				if r.Status != policy.Ready || r.ConfigSHA256 != goldenSHA256 || *r.Selection.Effort != "medium" {
					t.Error(r)
					return
				}
				*r.Selection.Effort = "caller"
				r.Selection.Model = "caller"
			}
		})
	}
	wg.Wait()
}
