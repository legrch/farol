package policy

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

func TestStatusOrdering(t *testing.T) {
	for _, tc := range []struct {
		name     string
		edit     func(*decoder)
		want     policy.Status
		requests int
	}{
		{"absent before invalid request", func(d *decoder) { d.p = nil; d.requestErr = errors.New("bad request") }, policy.ConfigMissing, 0},
		{"invalid policy before request", func(d *decoder) { d.policyErr = errors.New("bad policy"); d.requestErr = errors.New("bad request") }, policy.ConfigInvalid, 0},
		{"invalid policy value before request", func(d *decoder) { d.p.DefaultHarness = "missing" }, policy.ConfigInvalid, 0},
		{"invalid request before harness", func(d *decoder) { d.requestErr = errors.New("bad request"); d.r.Harness = ptr("absent") }, policy.SelectionInvalid, 1},
		{"invalid request value before harness", func(d *decoder) { d.r.Harness = ptr("absent"); d.r.Effort = ptr("") }, policy.SelectionInvalid, 1},
		{"missing harness before unsupported", func(d *decoder) { d.r.Harness = ptr("absent"); d.r.Model = ptr("absent") }, policy.HarnessMissing, 1},
		{"unsupported harness before missing model", func(d *decoder) { d.r.Harness = ptr("future"); d.r.Model = ptr("absent") }, policy.HarnessUnsupported, 1},
		{"unsupported default", func(d *decoder) { d.p.DefaultHarness = "future" }, policy.HarnessUnsupported, 1},
		{"missing model", func(d *decoder) { d.r.Model = ptr("absent") }, policy.ModelMissing, 1},
		{"prototype-looking missing own model", func(d *decoder) { d.r.Model = ptr("tostring") }, policy.ModelMissing, 1},
		{"ready", func(*decoder) {}, policy.Ready, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &decoder{p: fixture()}
			tc.edit(d)
			digest := goodDigest()
			got := resolved(New(Deps{
				Decoder:   d,
				Digester:  digest,
				Supported: []string{"codex"},
			}), nil, nil)
			if got.Status != tc.want || d.requestCalls != tc.requests || d.policyCalls != 1 {
				t.Fatalf("got %+v; decoder calls %d/%d", got, d.policyCalls, d.requestCalls)
			}
			if tc.want != policy.Ready && (digest.calls != 0 || got.Selection != nil || got.ConfigSHA256 != "") {
				t.Fatal("refusal carried selection or digested")
			}
			if tc.want == policy.Ready && digest.calls != 1 {
				t.Fatal("ready did not digest exactly once")
			}
		})
	}
}

func TestSelectionValues(t *testing.T) {
	for _, tc := range []struct {
		name    string
		request policy.Request
		alias   string
		model   string
		effort  *string
	}{
		{"default", policy.Request{}, "small", "fixture/small", ptr("medium")},
		{"explicit effort", policy.Request{Effort: ptr("Future_9-X")}, "small", "fixture/small", ptr("Future_9-X")},
		{"absent effort", policy.Request{Model: ptr("plain")}, "plain", "fixture/plain", nil},
		{"own constructor", policy.Request{Model: ptr("constructor")}, "constructor", "fixture/own", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &decoder{
				p: fixture(),
				r: tc.request,
			}
			r := resolved(New(Deps{
				Decoder:   d,
				Digester:  goodDigest(),
				Supported: []string{"codex"},
			}), nil, nil)
			if r.Status != policy.Ready || r.Selection.Harness != "codex" || r.Selection.ModelAlias != tc.alias || r.Selection.Model != tc.model || (r.Selection.Effort == nil) != (tc.effort == nil) {
				t.Fatalf("got %+v", r)
			}
			if tc.effort != nil && *r.Selection.Effort != *tc.effort {
				t.Fatal("effort changed")
			}
		})
	}
	// An explicit supported choice can bypass an unsupported configured default.
	d := &decoder{
		p: fixture(),
		r: policy.Request{Harness: ptr("codex")},
	}
	d.p.DefaultHarness = "future"
	if got := resolved(New(Deps{
		Decoder:   d,
		Digester:  goodDigest(),
		Supported: []string{"codex"},
	}), nil, nil); got.Status != policy.Ready {
		t.Fatal(got)
	}
}

func TestPolicyValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*policy.Policy)
	}{
		{"empty default", func(p *policy.Policy) { p.DefaultHarness = "" }},
		{"missing harness default", func(p *policy.Policy) { p.DefaultHarness = "absent" }},
		{"zero harnesses", func(p *policy.Policy) { p.Harnesses = nil }},
		{"too many harnesses", func(p *policy.Policy) {
			for i := range 17 {
				p.Harnesses[fmt.Sprintf("h%d", i)] = p.Harnesses["codex"]
			}
		}},
		{"invalid harness key", func(p *policy.Policy) { p.Harnesses["Bad"] = p.Harnesses["codex"] }},
		{"zero models", func(p *policy.Policy) { p.Harnesses["codex"] = policy.Harness{DefaultModel: "small"} }},
		{"too many models", func(p *policy.Policy) {
			for i := range 65 {
				p.Harnesses["codex"].Models[fmt.Sprintf("m%d", i)] = policy.Model{Model: "fixture/m"}
			}
		}},
		{"missing model default", func(p *policy.Policy) {
			h := p.Harnesses["codex"]
			h.DefaultModel = "absent"
			p.Harnesses["codex"] = h
		}},
		{"invalid model key", func(p *policy.Policy) {
			p.Harnesses["codex"].Models["bad..name"] = policy.Model{Model: "fixture/m"}
		}},
		{"invalid unselected model", func(p *policy.Policy) {
			p.Harnesses["future"].Models["small"] = policy.Model{Model: "bad model"}
		}},
		{"empty optional effort", func(p *policy.Policy) {
			p.Harnesses["future"].Models["small"] = policy.Model{
				Model:         "fixture/m",
				DefaultEffort: ptr(""),
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture()
			tc.edit(p)
			if r := resolved(New(Deps{
				Decoder:   &decoder{p: p},
				Digester:  goodDigest(),
				Supported: []string{"codex"},
			}), nil, nil); r.Status != policy.ConfigInvalid {
				t.Fatal(r)
			}
		})
	}
}

func TestDependenciesAndDigestFailures(t *testing.T) {
	for _, svc := range []*Capability{nil, New(Deps{
		Decoder:   nil,
		Digester:  goodDigest(),
		Supported: nil,
	}), New(Deps{
		Decoder:   &decoder{p: fixture()},
		Digester:  nil,
		Supported: []string{"codex"},
	})} {
		if r := resolved(svc, nil, nil); r.Status != policy.Unavailable || r.Selection != nil {
			t.Fatal(r)
		}
	}
	for _, value := range []string{"", strings.Repeat("A", 64), strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("g", 64)} {
		if r := resolved(New(Deps{
			Decoder:   &decoder{p: fixture()},
			Digester:  &digester{value: value},
			Supported: []string{"codex"},
		}), nil, nil); r.Status != policy.Unavailable {
			t.Fatal(r)
		}
	}
	if r := resolved(New(Deps{
		Decoder:   &decoder{p: fixture()},
		Digester:  &digester{err: errors.New("failure")},
		Supported: []string{"codex"},
	}), nil, nil); r.Status != policy.Unavailable {
		t.Fatal(r)
	}
	// Missing digester cannot override an earlier policy refusal.
	if r := resolved(New(Deps{
		Decoder:   &decoder{},
		Digester:  nil,
		Supported: nil,
	}), nil, nil); r.Status != policy.ConfigMissing {
		t.Fatal(r)
	}
}

func TestWireBoundsAndOrdering(t *testing.T) {
	d := &decoder{p: fixture()}
	s := New(Deps{
		Decoder:   d,
		Digester:  goodDigest(),
		Supported: []string{"codex"},
	})
	if r := resolved(s, make([]byte, policy.MaxPolicyBytes+1), nil); r.Status != policy.ConfigInvalid || d.policyCalls != 0 {
		t.Fatal(r)
	}
	if r := resolved(s, make([]byte, policy.MaxPolicyBytes), make([]byte, policy.MaxSelectionBytes+1)); r.Status != policy.SelectionInvalid || d.policyCalls != 1 || d.requestCalls != 0 {
		t.Fatal(r)
	}
	if r := resolved(s, nil, make([]byte, policy.MaxSelectionBytes)); r.Status != policy.Ready {
		t.Fatal(r)
	}
	d.p = nil
	if r := resolved(s, nil, make([]byte, policy.MaxSelectionBytes+1)); r.Status != policy.ConfigMissing {
		t.Fatal(r)
	}
}

func TestIndependentInputsAndReturns(t *testing.T) {
	p := fixture()
	request := policy.Request{Effort: ptr("explicit")}
	d := &decoder{
		p: p,
		r: request,
	}
	supported := []string{"codex"}
	s := New(Deps{
		Decoder:   d,
		Digester:  goodDigest(),
		Supported: supported,
	})
	supported[0] = "future"
	first := resolved(s, nil, nil)
	if first.Status != policy.Ready {
		t.Fatal(first)
	}
	*request.Effort = "changed"
	*p.Harnesses["codex"].Models["small"].DefaultEffort = "changed"
	if *first.Selection.Effort != "explicit" {
		t.Fatal("retained request pointer")
	}
	second := resolved(s, nil, nil)
	*second.Selection.Effort = "caller"
	second.Selection.Model = "caller"
	third := resolved(s, nil, nil)
	if third.Selection.Model != "fixture/small" || *third.Selection.Effort != "changed" || *first.Selection.Effort != "explicit" {
		t.Fatal("shared return state")
	}
	// Without a request override, default-effort pointers are copied too.
	d.r = policy.Request{}
	resolvedDefault := resolved(s, nil, nil)
	*p.Harnesses["codex"].Models["small"].DefaultEffort = "later"
	if *resolvedDefault.Selection.Effort != "changed" {
		t.Fatal("retained default pointer")
	}
}

type staticDecoder struct{}

func (staticDecoder) DecodePolicy([]byte) (*policy.Policy, error) { return fixture(), nil }
func (staticDecoder) DecodeSelection([]byte) (policy.Request, error) {
	return policy.Request{}, nil
}

type staticDigest struct{}

func (staticDigest) Digest(policy.Policy) (string, error) {
	return strings.Repeat("a", 64), nil
}

func TestConcurrentResolve(t *testing.T) {
	s := New(Deps{
		Decoder:   staticDecoder{},
		Digester:  staticDigest{},
		Supported: []string{"codex"},
	})
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for range 50 {
				r := resolved(s, nil, nil)
				if r.Status != policy.Ready || *r.Selection.Effort != "medium" {
					t.Error(r)
					return
				}
				*r.Selection.Effort = "caller"
			}
		})
	}
	wg.Wait()
}
