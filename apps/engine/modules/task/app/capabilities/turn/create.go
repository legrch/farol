package turn

import (
	"context"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (t *turn) create(ctx context.Context, req capabilityport.HandoffEffect) (none task.Receipt, err error) {
	if !validRequest(req) {
		return none, domain.ErrInvalid
	}
	// Replay uses the retained selection, never newly interpreted settings.
	if op, err := t.route.FindOperation(ctx, req.OperationID); err != nil {
		return none, domain.ErrUnknown
	} else if op != nil {
		if !op.Intent.Binding.Matches(req.Selection) {
			return none, domain.ErrConflict
		}
		replay, _, err := t.replay(ctx, req, "", nil)
		return replay, err
	}
	if !t.effects {
		return none, domain.ErrUnsupported
	}
	resolved, err := t.resolve(ctx, req.Selection)
	if err != nil {
		return none, err
	}
	if !resolved.Capabilities.Create {
		return none, domain.ErrUnsupported
	}
	initial, err := task.New(req.TaskID, resolved.Binding, task.Parent{})
	if err != nil {
		return none, err
	}
	before := repoport.Snapshot{Task: initial}
	intent := task.Intent{
		OperationID: req.OperationID,
		TaskID:      req.TaskID,
		Action:      task.Create,
		Binding:     resolved.Binding,
	}
	return t.execute(ctx, req.Message, intent, before, "")
}

type resolution struct {
	Binding      task.Binding
	Capabilities task.Capabilities
}

// resolve asks the authority for the binding of a selection and the provider for
// what it can do with it.
func (t *turn) resolve(ctx context.Context, selection task.Selection) (*resolution, error) {
	binding, err := t.authority.Resolve(ctx, selection)
	if err != nil {
		return nil, err
	}
	if !binding.Valid() || !binding.Matches(selection) {
		return nil, domain.ErrIdentity
	}
	if binding.Provider != task.Codex {
		return nil, domain.ErrUnavailable
	}
	caps, err := t.provider.Supports(ctx, binding)
	if err != nil {
		return nil, err
	}
	if err := t.recheck(ctx, binding); err != nil {
		return nil, err
	}
	return &resolution{binding, caps}, nil
}
