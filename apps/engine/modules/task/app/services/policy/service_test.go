package policy_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

func modelPolicy() *policy.Service {
	return policy.New(policyclient.JSONDecoder{}, policyclient.SHA256Digester{}, []string{"codex"})
}

// lateCancel is live for the first observation only.
type lateCancel struct {
	context.Context
	seen int
}

func (c *lateCancel) Err() error {
	c.seen++
	if c.seen > 1 {
		return context.Canceled
	}
	return nil
}

func TestModelsMapsTheCodexSelection(t *testing.T) {
	rules := modelPolicy()
	resolver := policy.Models{Policy: rules}
	config := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`)
	identity, err := rules.Identity(context.Background(), policy.IdentityQuery{Config: config})
	if err != nil {
		t.Fatal(err)
	}
	digest := identity.ConfigSHA256
	got, err := resolver.ResolveTaskSourceModel(context.Background(), config)
	if err != nil || got.Status != "ready" || got.Selection == nil || got.Selection.Harness != "codex" || got.Selection.ModelAlias != "small" ||
		got.Selection.Model != "fixture-model" || got.Selection.ConfigSHA256 != digest || got.Selection.Effort == nil || *got.Selection.Effort != "high" {
		t.Fatal(got, err)
	}
	got, err = resolver.ResolveTaskSourceModel(context.Background(), nil)
	if err != nil || got.Status != "config-missing" || got.Selection != nil {
		t.Fatal(got, err)
	}
}

func TestModelsRefusesWithoutALiveOwner(t *testing.T) {
	resolver := policy.Models{Policy: modelPolicy()}
	for name, call := range map[string]func() (capability.TaskSourceModelResolution, error){
		"nil context": func() (capability.TaskSourceModelResolution, error) { return resolver.ResolveTaskSourceModel(nil, nil) },
		"late cancel": func() (capability.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(&lateCancel{Context: context.Background()}, nil)
		},
		"absent owner": func() (capability.TaskSourceModelResolution, error) {
			return policy.Models{}.ResolveTaskSourceModel(context.Background(), nil)
		},
	} {
		if got, err := call(); !errors.Is(err, domain.ErrUnavailable) || got != (capability.TaskSourceModelResolution{}) {
			t.Fatal(name, got, err)
		}
	}
}

func TestTaskSourceModelResolverMapsTheCodexSelection(t *testing.T) {
	rules := modelPolicy()
	resolver := policy.Models{Policy: rules}
	config := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`)
	identity, err := rules.Identity(context.Background(), policy.IdentityQuery{Config: config})
	if err != nil {
		t.Fatal(err)
	}
	digest := identity.ConfigSHA256
	got, err := resolver.ResolveTaskSourceModel(context.Background(), config)
	if err != nil || got.Status != "ready" || got.Selection == nil || got.Selection.Harness != "codex" || got.Selection.ModelAlias != "small" ||
		got.Selection.Model != "fixture-model" || got.Selection.ConfigSHA256 != digest || got.Selection.Effort == nil || *got.Selection.Effort != "high" {
		t.Fatal(got, err)
	}
	got, err = resolver.ResolveTaskSourceModel(context.Background(), nil)
	if err != nil || got.Status != "config-missing" || got.Selection != nil {
		t.Fatal(got, err)
	}
	for name, call := range map[string]func() (capability.TaskSourceModelResolution, error){
		"nil context": func() (capability.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(nil, config)
		},
		"late cancel": func() (capability.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(&lateCancel{Context: context.Background()}, config)
		},
		"absent owner": func() (capability.TaskSourceModelResolution, error) {
			return policy.Models{}.ResolveTaskSourceModel(context.Background(), config)
		},
	} {
		if got, err := call(); !errors.Is(err, domain.ErrUnavailable) || got != (capability.TaskSourceModelResolution{}) {
			t.Fatal(name, got, err)
		}
	}
}

func TestTaskSettingsIdentityMapsEveryPolicyStatus(t *testing.T) {
	service := policy.New(policyclient.JSONDecoder{}, policyclient.SHA256Digester{}, []string{"codex"})
	valid := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model"}}}}}`)
	digest, err := service.Identity(context.Background(), policy.IdentityQuery{Config: valid})
	if err != nil {
		t.Fatal(err)
	}
	if digest.Status != policy.Ready || digest.ConfigSHA256 == "" {
		t.Fatalf("fixture policy is not ready: %#v", digest)
	}
	cases := []struct {
		name    string
		service *policy.Service
		raw     []byte
		want    capability.TaskSettingsPolicyIdentity
		wantErr bool
	}{
		{name: "ready", service: service, raw: valid, want: capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyValid, SHA256: digest.ConfigSHA256}},
		{name: "missing", service: service, raw: nil, want: capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyMissing}},
		{name: "invalid", service: service, raw: []byte(`{}`), want: capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyInvalid}},
		{name: "unavailable owner", service: nil, raw: valid, wantErr: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := policy.Identities{Policy: c.service}.IdentifyTaskPolicy(c.raw)
			if (err != nil) != c.wantErr || got != c.want {
				t.Fatalf("identity = %#v, %v; want %#v, error %v", got, err, c.want, c.wantErr)
			}
			if c.wantErr && err.Error() != "TASK_CURRENT_SETTINGS_UNAVAILABLE" {
				t.Fatalf("error = %q", err)
			}
		})
	}
}

func TestAgentModelsAnswerAsEffectiveDoes(t *testing.T) {
	models := policy.AgentModels{Policy: modelPolicy()}
	got, err := models.Effective(context.Background(), nil, runtimeModels())
	if err != nil || got.Model != "marked-model" || got.ModelAlias != "default" {
		t.Fatal(got, err)
	}
	if _, err := models.Effective(context.Background(), []byte("{"), runtimeModels()); !errors.Is(err, domain.ErrAgentModel) {
		t.Fatal(err)
	}
	if _, err := (policy.AgentModels{}).Effective(context.Background(), nil, runtimeModels()); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
}

func TestOnlyCodexIsAProvider(t *testing.T) {
	first := policy.Providers()
	if !slices.Equal(first, []string{"codex"}) {
		t.Fatal(first)
	}
	first[0] = "crossed"
	if got := policy.Providers(); got[0] != "codex" {
		t.Fatal("the list is shared", got)
	}
}
