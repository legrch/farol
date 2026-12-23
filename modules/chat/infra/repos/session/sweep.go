package session

import (
	"context"
	"slices"

	"github.com/legrch/farol/modules/chat/domain/session"
)

// Inventory is the live tasks of the task registry. Its zero value says the
// registry was not loaded, and then nothing is known to be an orphan.
type Inventory struct {
	Loaded bool
	Tasks  []string
}

// Swept is what one sweep did: the tasks whose context it deleted, the
// directories whose owner it could not tell, and the tasks it could not delete.
type Swept struct {
	Deleted    []string
	Unreadable int
	Failed     []string
}

// Sweep deletes the context a closed task left behind: only one whose session
// names exactly the binding this product gives a task that is not live, and
// only when the registry was really read.
func (s *Store) Sweep(ctx context.Context, live Inventory, bindingFor func(taskID string) session.Binding) (Swept, error) {
	var swept Swept
	if !live.Loaded {
		return swept, nil
	}
	listed, err := s.Tasks(ctx)
	if err != nil {
		return swept, err
	}
	for _, entry := range listed {
		switch task := entry.Binding.TaskID; {
		case !entry.Readable:
			swept.Unreadable++
		case slices.Contains(live.Tasks, task) || entry.Binding != bindingFor(task):
		case s.DeleteTask(ctx, entry.Binding) != nil:
			swept.Failed = append(swept.Failed, task)
		default:
			swept.Deleted = append(swept.Deleted, task)
		}
	}
	return swept, nil
}
