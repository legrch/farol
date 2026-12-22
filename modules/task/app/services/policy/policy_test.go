package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/modules/task/app/ports/client"
)

// Synthetic configured values prove policy only, never native harness support,
// catalogue availability, entitlement, permission or provider execution.
func resolved(s *Service, config, selection []byte) ResolveResult {
	out, err := s.Resolve(context.Background(), ResolveQuery{Config: config, Selection: selection})
	if err != nil {
		panic(err)
	}
	return *out
}
func identified(s *Service, config []byte) IdentityResult {
	out, err := s.Identity(context.Background(), IdentityQuery{Config: config})
	if err != nil {
		panic(err)
	}
	return *out
}

func ptr(s string) *string { return &s }
func fixture() *client.TaskModelPolicy {
	return &client.TaskModelPolicy{DefaultHarness: "codex", Harnesses: map[string]client.TaskModelHarness{
		"codex": {DefaultModel: "small", Models: map[string]client.TaskModel{
			"small":       {Model: "fixture/small", DefaultEffort: ptr("medium")},
			"plain":       {Model: "fixture/plain"},
			"constructor": {Model: "fixture/own"},
		}},
		"future": {DefaultModel: "small", Models: map[string]client.TaskModel{"small": {Model: "fixture/future"}}},
	}}
}

type decoder struct {
	p                         *client.TaskModelPolicy
	r                         client.TaskModelPolicyRequest
	policyErr, requestErr     error
	policyCalls, requestCalls int
}

func (d *decoder) DecodePolicy([]byte) (*client.TaskModelPolicy, error) {
	d.policyCalls++
	return d.p, d.policyErr
}
func (d *decoder) DecodeSelection([]byte) (client.TaskModelPolicyRequest, error) {
	d.requestCalls++
	return d.r, d.requestErr
}

type digester struct {
	value string
	err   error
	input client.TaskModelPolicy
	calls int
}

func (d *digester) Digest(p client.TaskModelPolicy) (string, error) {
	d.calls++
	d.input = p
	return d.value, d.err
}
func goodDigest() *digester { return &digester{value: strings.Repeat("a", 64)} }

func TestStatusOrdering(t *testing.T) {
	for _, tc := range []struct {
		name     string
		edit     func(*decoder)
		want     Status
		requests int
	}{
		{"absent before invalid request", func(d *decoder) { d.p = nil; d.requestErr = errors.New("bad request") }, ConfigMissing, 0},
		{"invalid policy before request", func(d *decoder) { d.policyErr = errors.New("bad policy"); d.requestErr = errors.New("bad request") }, ConfigInvalid, 0},
		{"invalid policy value before request", func(d *decoder) { d.p.DefaultHarness = "missing" }, ConfigInvalid, 0},
		{"invalid request before harness", func(d *decoder) { d.requestErr = errors.New("bad request"); d.r.Harness = ptr("absent") }, SelectionInvalid, 1},
		{"invalid request value before harness", func(d *decoder) { d.r.Harness = ptr("absent"); d.r.Effort = ptr("") }, SelectionInvalid, 1},
		{"missing harness before unsupported", func(d *decoder) { d.r.Harness = ptr("absent"); d.r.Model = ptr("absent") }, HarnessMissing, 1},
		{"unsupported harness before missing model", func(d *decoder) { d.r.Harness = ptr("future"); d.r.Model = ptr("absent") }, HarnessUnsupported, 1},
		{"unsupported default", func(d *decoder) { d.p.DefaultHarness = "future" }, HarnessUnsupported, 1},
		{"missing model", func(d *decoder) { d.r.Model = ptr("absent") }, ModelMissing, 1},
		{"prototype-looking missing own model", func(d *decoder) { d.r.Model = ptr("tostring") }, ModelMissing, 1},
		{"ready", func(*decoder) {}, Ready, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &decoder{p: fixture()}
			tc.edit(d)
			digest := goodDigest()
			got := resolved(New(d, digest, []string{"codex"}), nil, nil)
			if got.Status != tc.want || d.requestCalls != tc.requests || d.policyCalls != 1 {
				t.Fatalf("got %+v; decoder calls %d/%d", got, d.policyCalls, d.requestCalls)
			}
			if tc.want != Ready && (digest.calls != 0 || got.Selection != nil || got.ConfigSHA256 != "") {
				t.Fatal("refusal carried selection or digested")
			}
			if tc.want == Ready && digest.calls != 1 {
				t.Fatal("ready did not digest exactly once")
			}
		})
	}
}

func TestSelectionValues(t *testing.T) {
	for _, tc := range []struct {
		name         string
		request      client.TaskModelPolicyRequest
		alias, model string
		effort       *string
	}{
		{"default", client.TaskModelPolicyRequest{}, "small", "fixture/small", ptr("medium")},
		{"explicit effort", client.TaskModelPolicyRequest{Effort: ptr("Future_9-X")}, "small", "fixture/small", ptr("Future_9-X")},
		{"absent effort", client.TaskModelPolicyRequest{Model: ptr("plain")}, "plain", "fixture/plain", nil},
		{"own constructor", client.TaskModelPolicyRequest{Model: ptr("constructor")}, "constructor", "fixture/own", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &decoder{p: fixture(), r: tc.request}
			r := resolved(New(d, goodDigest(), []string{"codex"}), nil, nil)
			if r.Status != Ready || r.Selection.Harness != "codex" || r.Selection.ModelAlias != tc.alias || r.Selection.Model != tc.model || (r.Selection.Effort == nil) != (tc.effort == nil) {
				t.Fatalf("got %+v", r)
			}
			if tc.effort != nil && *r.Selection.Effort != *tc.effort {
				t.Fatal("effort changed")
			}
		})
	}
	// An explicit supported choice can bypass an unsupported configured default.
	d := &decoder{p: fixture(), r: client.TaskModelPolicyRequest{Harness: ptr("codex")}}
	d.p.DefaultHarness = "future"
	if got := resolved(New(d, goodDigest(), []string{"codex"}), nil, nil); got.Status != Ready {
		t.Fatal(got)
	}
}

func TestPolicyValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*client.TaskModelPolicy)
	}{
		{"empty default", func(p *client.TaskModelPolicy) { p.DefaultHarness = "" }},
		{"missing harness default", func(p *client.TaskModelPolicy) { p.DefaultHarness = "absent" }},
		{"zero harnesses", func(p *client.TaskModelPolicy) { p.Harnesses = nil }},
		{"too many harnesses", func(p *client.TaskModelPolicy) {
			for i := range 17 {
				p.Harnesses[fmt.Sprintf("h%d", i)] = p.Harnesses["codex"]
			}
		}},
		{"invalid harness key", func(p *client.TaskModelPolicy) { p.Harnesses["Bad"] = p.Harnesses["codex"] }},
		{"zero models", func(p *client.TaskModelPolicy) { p.Harnesses["codex"] = client.TaskModelHarness{DefaultModel: "small"} }},
		{"too many models", func(p *client.TaskModelPolicy) {
			for i := range 65 {
				p.Harnesses["codex"].Models[fmt.Sprintf("m%d", i)] = client.TaskModel{Model: "fixture/m"}
			}
		}},
		{"missing model default", func(p *client.TaskModelPolicy) {
			h := p.Harnesses["codex"]
			h.DefaultModel = "absent"
			p.Harnesses["codex"] = h
		}},
		{"invalid model key", func(p *client.TaskModelPolicy) {
			p.Harnesses["codex"].Models["bad..name"] = client.TaskModel{Model: "fixture/m"}
		}},
		{"invalid unselected model", func(p *client.TaskModelPolicy) {
			p.Harnesses["future"].Models["small"] = client.TaskModel{Model: "bad model"}
		}},
		{"empty optional effort", func(p *client.TaskModelPolicy) {
			p.Harnesses["future"].Models["small"] = client.TaskModel{Model: "fixture/m", DefaultEffort: ptr("")}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := fixture()
			tc.edit(p)
			if r := resolved(New(&decoder{p: p}, goodDigest(), []string{"codex"}), nil, nil); r.Status != ConfigInvalid {
				t.Fatal(r)
			}
		})
	}
}

func TestExactASCIILimits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		valid     func(string) bool
		good, bad []string
	}{
		{"label", taskName, []string{"a", "a0", "a-b_c.d", "constructor", "tostring", "hasownproperty", strings.Repeat("a", 80)}, []string{"", "A", "0a", "_a", "a_", "a..b", "a--b", "a._b", "é", strings.Repeat("a", 81)}},
		{"effort", effortName, []string{"A_-9", strings.Repeat("A", 40)}, []string{"", "a.b", "é", strings.Repeat("a", 41)}},
		{"model", runtimeModel, []string{"A_-.//9", strings.Repeat("A", 120)}, []string{"", "a b", "a:b", "é", strings.Repeat("a", 121)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, value := range tc.good {
				if !tc.valid(value) {
					t.Errorf("rejected %q", value)
				}
			}
			for _, value := range tc.bad {
				if tc.valid(value) {
					t.Errorf("accepted %q", value)
				}
			}
		})
	}
	// Both exact count limits are allowed, independently of the raw JSON limit.
	p := fixture()
	p.Harnesses = map[string]client.TaskModelHarness{}
	for i := range 16 {
		h := client.TaskModelHarness{DefaultModel: "m0", Models: map[string]client.TaskModel{}}
		for j := range 64 {
			h.Models[fmt.Sprintf("m%d", j)] = client.TaskModel{Model: "fixture/m"}
		}
		p.Harnesses[fmt.Sprintf("h%d", i)] = h
	}
	p.DefaultHarness = "h0"
	if !validPolicy(*p) {
		t.Fatal("exact counts rejected")
	}
}

func TestDependenciesAndDigestFailures(t *testing.T) {
	for _, svc := range []*Service{nil, New(nil, goodDigest(), nil), New(&decoder{p: fixture()}, nil, []string{"codex"})} {
		if r := resolved(svc, nil, nil); r.Status != Unavailable || r.Selection != nil {
			t.Fatal(r)
		}
	}
	for _, value := range []string{"", strings.Repeat("A", 64), strings.Repeat("a", 63), strings.Repeat("a", 65), strings.Repeat("g", 64)} {
		if r := resolved(New(&decoder{p: fixture()}, &digester{value: value}, []string{"codex"}), nil, nil); r.Status != Unavailable {
			t.Fatal(r)
		}
	}
	if r := resolved(New(&decoder{p: fixture()}, &digester{err: errors.New("failure")}, []string{"codex"}), nil, nil); r.Status != Unavailable {
		t.Fatal(r)
	}
	// Missing digester cannot override an earlier policy refusal.
	if r := resolved(New(&decoder{}, nil, nil), nil, nil); r.Status != ConfigMissing {
		t.Fatal(r)
	}
}

func TestWireBoundsAndOrdering(t *testing.T) {
	d := &decoder{p: fixture()}
	s := New(d, goodDigest(), []string{"codex"})
	if r := resolved(s, make([]byte, MaxPolicyBytes+1), nil); r.Status != ConfigInvalid || d.policyCalls != 0 {
		t.Fatal(r)
	}
	if r := resolved(s, make([]byte, MaxPolicyBytes), make([]byte, MaxSelectionBytes+1)); r.Status != SelectionInvalid || d.policyCalls != 1 || d.requestCalls != 0 {
		t.Fatal(r)
	}
	if r := resolved(s, nil, make([]byte, MaxSelectionBytes)); r.Status != Ready {
		t.Fatal(r)
	}
	d.p = nil
	if r := resolved(s, nil, make([]byte, MaxSelectionBytes+1)); r.Status != ConfigMissing {
		t.Fatal(r)
	}
}

func TestIndependentInputsAndReturns(t *testing.T) {
	p := fixture()
	request := client.TaskModelPolicyRequest{Effort: ptr("explicit")}
	d := &decoder{p: p, r: request}
	supported := []string{"codex"}
	s := New(d, goodDigest(), supported)
	supported[0] = "future"
	first := resolved(s, nil, nil)
	if first.Status != Ready {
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
	d.r = client.TaskModelPolicyRequest{}
	resolvedDefault := resolved(s, nil, nil)
	*p.Harnesses["codex"].Models["small"].DefaultEffort = "later"
	if *resolvedDefault.Selection.Effort != "changed" {
		t.Fatal("retained default pointer")
	}
}

type staticDecoder struct{}

func (staticDecoder) DecodePolicy([]byte) (*client.TaskModelPolicy, error) { return fixture(), nil }
func (staticDecoder) DecodeSelection([]byte) (client.TaskModelPolicyRequest, error) {
	return client.TaskModelPolicyRequest{}, nil
}

type staticDigest struct{}

func (staticDigest) Digest(client.TaskModelPolicy) (string, error) {
	return strings.Repeat("a", 64), nil
}

func TestConcurrentResolve(t *testing.T) {
	s := New(staticDecoder{}, staticDigest{}, []string{"codex"})
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for range 50 {
				r := resolved(s, nil, nil)
				if r.Status != Ready || *r.Selection.Effort != "medium" {
					t.Error(r)
					return
				}
				*r.Selection.Effort = "caller"
			}
		})
	}
	wg.Wait()
}

// The answer of Resolve as it is sent: absent effort, selection and digest are
// omitted.
func TestResolveResultGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value ResolveResult
		want  string
	}{
		{"ResolveFull", ResolveResult{Status: Ready, Selection: &Selection{Harness: "codex", ModelAlias: "small", Model: "fixture/<&>", Effort: ptr("medium")}, ConfigSHA256: "digest"}, `{"status":"ready","selection":{"harness":"codex","modelAlias":"small","model":"fixture/\u003c\u0026\u003e","effort":"medium"},"configSha256":"digest"}`},
		{"ResolveNoEffort", ResolveResult{Status: Ready, Selection: &Selection{Harness: "codex", ModelAlias: "plain", Model: "fixture/plain"}}, `{"status":"ready","selection":{"harness":"codex","modelAlias":"plain","model":"fixture/plain"}}`},
		{"ResolveRefused", ResolveResult{Status: ModelMissing}, `{"status":"model-missing"}`},
	} {
		got, err := json.Marshal(tc.value)
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		var read ResolveResult
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, tc.value) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}
