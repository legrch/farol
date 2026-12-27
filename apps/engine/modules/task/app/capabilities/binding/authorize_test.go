package binding

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type pinnedAuthority struct {
	binding  task.Binding
	err      error
	rechecks int
	parent   task.Parent
}

func (a *pinnedAuthority) Resolve(context.Context, task.Selection) (task.Binding, error) {
	return a.binding, a.err
}

func (a *pinnedAuthority) Recheck(context.Context, task.Binding) error { a.rechecks++; return a.err }

func (a *pinnedAuthority) RecheckParent(_ context.Context, p task.Parent) error {
	a.parent = p
	return a.err
}
