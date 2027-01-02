package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/document"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func (r *Repo) load(key string, id mutation.Identity) (*mutation.State, []byte, error) {
	raw, err := r.disk.Read(key)
	if err != nil {
		return nil, nil, fault.Unavailable()
	}
	if raw == nil {
		return nil, nil, nil
	}
	state, err := document.Decode(raw)
	if err != nil {
		return nil, raw, err
	}
	if state.Binding().Identity != id {
		return nil, nil, fault.NewFailure("WORKSPACE_MUTATION_BINDING_MISMATCH")
	}
	return state, raw, nil
}

// LoadMutation neither admits, writes, syncs, creates directories nor removes staging.
// A fenced writer cannot label visible but unconfirmed publication "durable".
func (r *Repo) LoadMutation(ctx context.Context, id mutation.Identity) (*mutation.State, error) {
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
	state, raw, err := r.load(key, id)
	if err != nil {
		if id.Scope == mutation.ScopeConnector && raw != nil {
			if owner := commandClient(raw, id); owner.Valid() {
				return nil, &fault.Failure{
					Code:  "WORKSPACE_MUTATION_STATE_CORRUPT",
					Owner: owner,
				}
			}
		}
		return nil, err
	}
	if err = r.ready(ctx); err != nil {
		return nil, err
	}
	return state, nil
}

// commandClient accepts only a complete canonical reservation or manifest for id.
func commandClient(raw []byte, id mutation.Identity) identity.Client {
	switch version, _ := document.Declared(raw); version {
	case 4:
		scope, intent, err := document.DecodeProcess(raw)
		if err == nil && document.ProcessIdentity(scope, intent.OperationID) == id {
			return scope.Host.Client
		}
	case 5, 6:
		result, _, err := document.DecodeProcessTerminal(raw)
		if err == nil && document.ProcessIdentity(result.Scope, result.Intent.OperationID) == id {
			return result.Scope.Host.Client
		}
	}
	return ""
}
