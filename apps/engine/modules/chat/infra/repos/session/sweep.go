package session

import (
	"context"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

// The inventory and the answer of a sweep are the domain's.
type (
	Inventory = session.Inventory
	Swept     = session.Swept
)

// SweepTasks deletes the context a closed task left behind: only one whose session
// names exactly the binding this product gives a task that is not live, and
// only when the registry was really read.
func (s *Repo) SweepTasks(ctx context.Context, params repoport.SweepTasksParams) (Swept, error) {
	var swept Swept
	if !params.Live.Loaded {
		return swept, nil
	}
	listed, err := s.ListTasks(ctx)
	if err != nil {
		return swept, err
	}
	for _, entry := range listed {
		switch task := entry.Binding.TaskID; {
		case !entry.Readable:
			swept.Unreadable++
		case !params.Live.Closed(entry, params.BindingFor):
		case s.DeleteTask(ctx, entry.Binding) != nil:
			swept.Failed = append(swept.Failed, task)
		default:
			swept.Deleted = append(swept.Deleted, task)
		}
	}
	return swept, nil
}
