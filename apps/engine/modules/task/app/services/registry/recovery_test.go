package registry

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

// contexts is a labelled double of what keeps the tasks' conversations.
type contexts struct {
	asked   [][]string
	loaded  []bool
	found   client.ContextRecovery
	err     error
	deleted []string
	// during runs inside a recovery.
	during func(context.Context)
}

func (c *contexts) Recover(ctx context.Context, tasks []string, loaded bool) (client.ContextRecovery, error) {
	c.asked, c.loaded = append(c.asked, slices.Clone(tasks)), append(c.loaded, loaded)
	if c.during != nil {
		c.during(ctx)
	}
	return c.found, c.err
}

func (c *contexts) Delete(_ context.Context, task string) error {
	c.deleted = append(c.deleted, task)
	return c.err
}

// keeping is an opened service over contexts, whose file held the tasks that an
// earlier run admitted.
func keeping(t *testing.T, tasks int) (*world, *contexts) {
	t.Helper()
	w, kept := opened(t), &contexts{}
	for range tasks {
		w.admit()
	}
	must[*CloseResult](t)(w.s.Close(background, CloseCommand{}))
	parts := w.parts()
	parts.Contexts = kept
	w.s = New(parts)
	must[*OpenResult](t)(w.s.Open(background, OpenCommand{}))
	return w, kept
}
