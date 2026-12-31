package source_test

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	sourcesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

type resolver struct{ owner *policy.Service }

func (r resolver) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	out, err := r.owner.Resolve(ctx, policy.ResolveQuery{Config: raw, Selection: []byte(`{"harness":"codex"}`)})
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
	return resolver{policy.New(policyclient.JSONDecoder{}, policyclient.SHA256Digester{}, []string{"codex"})}
}

func service() *sourcesvc.Service { return sourcesvc.New(settings.JSONDecoder{}, modelResolver()) }

func (f resolveFunc) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	return f(ctx, raw)
}
