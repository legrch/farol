package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// LoadProcessTerminal is read-only. Nil means qualified missing or a valid v4
// reservation or a result held by another client. Root must apply current
// READ owner/profile/computer/workspace authority before disclosure.
// A saved result is never authority to restart.
func (r *Repo) LoadProcessTerminal(ctx context.Context, params repoport.LoadProcessTerminalParams) (*process.Completion, error) {
	id := params.Identity
	if id.Scope != mutation.ScopeConnector || !params.Client.Valid() {
		return nil, fault.NewFailure("WORKSPACE_MUTATION_STATE_INVALID")
	}
	key, err := document.RecordKey(id)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, fault.Unavailable()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	raw, err := r.disk.Read(key)
	if err != nil {
		return nil, fault.Unavailable()
	}
	if raw == nil {
		return nil, r.ready(ctx)
	}
	if scope, intent, err := document.DecodeProcess(raw); err == nil {
		if document.ProcessIdentity(scope, intent.OperationID) != id {
			return nil, fault.NewFailure("WORKSPACE_MUTATION_BINDING_MISMATCH")
		}
		return nil, r.ready(ctx)
	}
	if version, _ := document.Declared(raw); version == 3 {
		if record, err := document.Decode(raw); err == nil && record.Binding().Identity == id {
			return nil, &fault.Failure{
				Code:  "WORKSPACE_MUTATION_STATE_CORRUPT",
				Owner: record.Binding().Connector.Client,
			}
		}
	}
	result, err := r.readProcessTerminal(ctx, key, params, raw)
	if err != nil {
		return nil, err
	}
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	if result == nil {
		return nil, nil
	}
	copy := result.Clone()
	return &copy, nil
}
