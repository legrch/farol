package policy_test

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	modelnative "github.com/legrch/farol/apps/engine/modules/task/infra/policy"
)

func modelPolicy() *modelapp.Service {
	return modelapp.New(modelnative.JSONDecoder{}, modelnative.SHA256Digester{}, []string{"codex"})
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
	policy := modelPolicy()
	resolver := modelapp.Models{Policy: policy}
	config := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`)
	identity, err := policy.Identity(context.Background(), modelapp.IdentityQuery{Config: config})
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
	resolver := modelapp.Models{Policy: modelPolicy()}
	for name, call := range map[string]func() (capability.TaskSourceModelResolution, error){
		"nil context": func() (capability.TaskSourceModelResolution, error) { return resolver.ResolveTaskSourceModel(nil, nil) },
		"late cancel": func() (capability.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(&lateCancel{Context: context.Background()}, nil)
		},
		"absent owner": func() (capability.TaskSourceModelResolution, error) {
			return modelapp.Models{}.ResolveTaskSourceModel(context.Background(), nil)
		},
	} {
		if got, err := call(); !errors.Is(err, task.ErrUnavailable) || got != (capability.TaskSourceModelResolution{}) {
			t.Fatal(name, got, err)
		}
	}
}

func TestTaskSourceModelResolverMapsTheCodexSelection(t *testing.T) {
	policy := modelPolicy()
	resolver := modelapp.Models{Policy: policy}
	config := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`)
	identity, err := policy.Identity(context.Background(), modelapp.IdentityQuery{Config: config})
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
			return modelapp.Models{}.ResolveTaskSourceModel(context.Background(), config)
		},
	} {
		if got, err := call(); !errors.Is(err, task.ErrUnavailable) || got != (capability.TaskSourceModelResolution{}) {
			t.Fatal(name, got, err)
		}
	}
}
