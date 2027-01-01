package source_test

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/source"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

func modelResolver() capability.TaskSourceModelResolver {
	return policy.New(policy.Deps{Decoder: policyclient.JSONDecoder{}, Digester: policyclient.SHA256Digester{}, Supported: []string{"codex"}})
}

func service() *source.Service { return source.New(settings.JSONDecoder{}, modelResolver()) }

func (f resolveFunc) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	return f(ctx, raw)
}
