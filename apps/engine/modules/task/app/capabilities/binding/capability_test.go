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

var (
	selected = task.Binding{Provider: task.Codex, Model: "selected-model"}
	other    = task.Binding{Provider: task.Codex, Model: "other-model"}
)

// pinned is a route on its selected binding over a delegate that agrees.
func pinned() (context.Context, *pinnedAuthority, *Capability) {
	delegate := &pinnedAuthority{binding: selected}
	return context.Background(), delegate, New(selected, delegate)
}
