package source_test

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	policy "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	decoder "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

type resolver struct{ owner *modelapp.Service }

func (r resolver) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	out, err := r.owner.Resolve(ctx, modelapp.ResolveQuery{Config: raw, Selection: []byte(`{"harness":"codex"}`)})
	if err != nil {
		return capability.TaskSourceModelResolution{}, err
	}
	result := capability.TaskSourceModelResolution{Status: string(out.Status)}
	if out.Selection != nil {
		result.Selection = &source.Selection{Harness: out.Selection.Harness, ModelAlias: out.Selection.ModelAlias, Model: out.Selection.Model, Effort: out.Selection.Effort, ConfigSHA256: out.ConfigSHA256}
	}
	return result, nil
}

func modelResolver() resolver {
	return resolver{modelapp.New(policy.JSONDecoder{}, policy.SHA256Digester{}, []string{"codex"})}
}

func service() *app.Service { return app.New(decoder.JSONDecoder{}, modelResolver()) }

func (f resolveFunc) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	return f(ctx, raw)
}
