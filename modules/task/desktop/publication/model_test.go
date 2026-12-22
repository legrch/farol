package publication

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/task/app/port"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
	"github.com/legrch/farol/modules/task/domain/task"
	modelnative "github.com/legrch/farol/modules/task/infra/modelpolicy"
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
	resolver := Models(policy)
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
	resolver := Models(modelPolicy())
	for name, call := range map[string]func() (port.TaskSourceModelResolution, error){
		"nil context": func() (port.TaskSourceModelResolution, error) { return resolver.ResolveTaskSourceModel(nil, nil) },
		"late cancel": func() (port.TaskSourceModelResolution, error) {
			return resolver.ResolveTaskSourceModel(&lateCancel{Context: context.Background()}, nil)
		},
		"absent owner": func() (port.TaskSourceModelResolution, error) {
			return Models(nil).ResolveTaskSourceModel(context.Background(), nil)
		},
	} {
		if got, err := call(); !errors.Is(err, task.ErrUnavailable) || got != (port.TaskSourceModelResolution{}) {
			t.Fatal(name, got, err)
		}
	}
}
