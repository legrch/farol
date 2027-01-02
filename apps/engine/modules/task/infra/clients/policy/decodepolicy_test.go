package policy_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

var _ clientport.TaskModelPolicyDecoder = policyclient.JSONDecoder{}
var _ clientport.TaskModelPolicyDigester = policyclient.SHA256Digester{}

// Static fixtures derive from apps/desktop/engine/bridge/task/settings.ts and the independent Chat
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

func TestCanonicalIdentityGolden(t *testing.T) {
	for _, raw := range []string{defaultPolicy, reordered} {
		s := policycap.New(policycap.Deps{
			Decoder:   policyclient.JSONDecoder{},
			Digester:  policyclient.SHA256Digester{},
			Supported: []string{"browser"},
		})
		for _, request := range []string{`{}`, `{"model":"wide","effort":"max"}`, `{"model":"plain"}`} {
			r := resolved(s, []byte(raw), []byte(request))
			if r.Status != policy.Ready || r.ConfigSHA256 != goldenSHA256 || r.ConfigSHA256 != sum(canonical) {
				t.Fatalf("golden mismatch: %+v", r)
			}
		}
	}
	for _, replacement := range []struct {
		from string
		to   string
	}{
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

func TestWirePolicyCounts(t *testing.T) {
	for _, tc := range []struct {
		harnesses int
		models    int
		want      policy.Status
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
		s := policycap.New(policycap.Deps{
			Decoder:   policyclient.JSONDecoder{},
			Digester:  policyclient.SHA256Digester{},
			Supported: []string{"h0"},
		})
		if r := resolved(s, []byte(raw), []byte(`{}`)); r.Status != tc.want {
			t.Fatalf("counts %d/%d: %+v", tc.harnesses, tc.models, r)
		}
	}
}
