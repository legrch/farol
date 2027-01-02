package policy

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

// Synthetic configured values prove policy only, never native harness support,
// catalogue availability, entitlement, permission or provider execution.
func resolved(c *Capability, config, selection []byte) policy.Resolution {
	out, err := c.Resolve(context.Background(), capabilityport.ResolveParams{
		Config:    config,
		Selection: selection,
	})
	if err != nil {
		panic(err)
	}
	return out
}

func ptr(s string) *string { return &s }
func fixture() *policy.Policy {
	return &policy.Policy{
		DefaultHarness: "codex",
		Harnesses: map[string]policy.Harness{
			"codex": {
				DefaultModel: "small",
				Models: map[string]policy.Model{
					"small":       {Model: "fixture/small", DefaultEffort: ptr("medium")},
					"plain":       {Model: "fixture/plain"},
					"constructor": {Model: "fixture/own"},
				},
			},
			"future": {DefaultModel: "small", Models: map[string]policy.Model{"small": {Model: "fixture/future"}}},
		},
	}
}

type decoder struct {
	p            *policy.Policy
	r            policy.Request
	policyErr    error
	requestErr   error
	policyCalls  int
	requestCalls int
}

func (d *decoder) FindPolicy([]byte) (*policy.Policy, error) {
	d.policyCalls++
	return d.p, d.policyErr
}
func (d *decoder) DecodeSelection([]byte) (policy.Request, error) {
	d.requestCalls++
	return d.r, d.requestErr
}

type digester struct {
	value string
	err   error
	input policy.Policy
	calls int
}

func (d *digester) Digest(p policy.Policy) (string, error) {
	d.calls++
	d.input = p
	return d.value, d.err
}
func goodDigest() *digester { return &digester{value: strings.Repeat("a", 64)} }

func TestIdentityPreservesCanonicalResolveBytes(t *testing.T) {
	d := &decoder{p: fixture()}
	hash := goodDigest()
	s := New(Deps{
		Decoder:   d,
		Digester:  hash,
		Supported: []string{"codex"},
	})
	resolved := resolved(s, nil, nil)
	before := hash.input
	identity, err := s.IdentifyTaskPolicy(nil)
	if err != nil || identity.Kind != capabilityport.TaskSettingsPolicyValid || identity.SHA256 != resolved.ConfigSHA256 || !reflect.DeepEqual(hash.input, before) {
		t.Fatalf("canonical identity changed: %+v", identity)
	}
	// The digest covers the complete decoded policy.
	if !reflect.DeepEqual(before, *fixture()) {
		t.Fatalf("digested policy: %+v", before)
	}
	if d.requestCalls != 1 {
		t.Fatal("Identity selected a harness")
	}
	// Identity includes every valid policy regardless of executable support.
	for _, supported := range [][]string{nil, {"codex"}} {
		d := &decoder{p: fixture()}
		delete(d.p.Harnesses, "codex")
		d.p.DefaultHarness = "future"
		digest := goodDigest()
		got, err := New(Deps{
			Decoder:   d,
			Digester:  digest,
			Supported: supported,
		}).IdentifyTaskPolicy(nil)
		if err != nil || got.Kind != capabilityport.TaskSettingsPolicyValid || digest.input.Harnesses["future"].Models["small"].Model != "fixture/future" || d.requestCalls != 0 {
			t.Fatalf("no-codex identity: %+v", got)
		}
	}
}
func TestIdentityClassesAndUnavailable(t *testing.T) {
	for _, tc := range []struct {
		name   string
		d      *decoder
		digest *digester
		want   capabilityport.TaskSettingsPolicyKind
	}{
		{"missing", &decoder{}, goodDigest(), capabilityport.TaskSettingsPolicyMissing},
		{"decode invalid", &decoder{policyErr: errors.New("bad")}, goodDigest(), capabilityport.TaskSettingsPolicyInvalid},
		{"semantic invalid", &decoder{p: fixture()}, goodDigest(), capabilityport.TaskSettingsPolicyInvalid},
		{"digest failure", &decoder{p: fixture()}, &digester{err: errors.New("private")}, capabilityport.TaskSettingsPolicyValid},
		{"digest shape", &decoder{p: fixture()}, &digester{value: "not-a-digest"}, capabilityport.TaskSettingsPolicyValid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "semantic invalid" {
				tc.d.p.DefaultHarness = "absent"
			}
			got, err := New(Deps{
				Decoder:  tc.d,
				Digester: tc.digest,
			}).IdentifyTaskPolicy(nil)
			if got.Kind != tc.want || got.SHA256 != "" || (err != nil) != (tc.want == capabilityport.TaskSettingsPolicyValid) {
				t.Fatalf("%+v", got)
			}
		})
	}
	for _, c := range []*Capability{nil, New(Deps{}), New(Deps{Decoder: &decoder{p: fixture()}})} {
		if got, err := c.IdentifyTaskPolicy(nil); err == nil {
			t.Fatal(got)
		}
	}
	if got, err := New(Deps{
		Decoder:  &decoder{p: fixture()},
		Digester: goodDigest(),
	}).IdentifyTaskPolicy(make([]byte, policy.MaxPolicyBytes+1)); err != nil || got.Kind != capabilityport.TaskSettingsPolicyInvalid {
		t.Fatal(got, err)
	}
}
