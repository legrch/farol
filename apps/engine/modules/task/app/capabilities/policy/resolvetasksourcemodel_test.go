package policy_test

import (
	"context"
	"errors"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

func modelPolicy() *policycap.Capability {
	return policycap.New(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: policy.Supported(),
	})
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

func TestTaskSourceModelResolverMapsTheCodexSelection(t *testing.T) {
	resolver := modelPolicy()
	config := []byte(`{"defaultHarness":"codex","harnesses":{"codex":{"defaultModel":"small","models":{"small":{"model":"fixture-model","defaultEffort":"high"}}}}}`)
	identity, err := resolver.IdentifyTaskPolicy(config)
	if err != nil {
		t.Fatal(err)
	}
	digest := identity.SHA256
	got, err := resolver.ResolveTaskSourceModel(context.Background(), config)
	if err != nil || got.Status != "ready" || got.Selection == nil || got.Selection.Harness != "codex" || got.Selection.ModelAlias != "small" ||
		got.Selection.Model != "fixture-model" || got.Selection.ConfigSHA256 != digest || got.Selection.Effort == nil || *got.Selection.Effort != "high" {
		t.Fatal(got, err)
	}
	got, err = resolver.ResolveTaskSourceModel(context.Background(), nil)
	if err != nil || got.Status != "config-missing" || got.Selection != nil {
		t.Fatal(got, err)
	}
	for name, call := range map[string]func() (capabilityport.TaskSourceModelResolution, error){
		"nil context": func() (capabilityport.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(nil, config)
		},
		"late cancel": func() (capabilityport.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(&lateCancel{Context: context.Background()}, config)
		},
		"absent owner": func() (capabilityport.TaskSourceModelResolution, error) {
			return (*policycap.Capability)(nil).ResolveTaskSourceModel(context.Background(), config)
		},
	} {
		if got, err := call(); !errors.Is(err, domain.ErrUnavailable) || got != (capabilityport.TaskSourceModelResolution{}) {
			t.Fatal(name, got, err)
		}
	}
}
