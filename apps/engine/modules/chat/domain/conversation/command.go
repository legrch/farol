package conversation

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// Verb is what the desktop is asked to do with a task.
type Verb string

const (
	CreateTask   Verb = "create"
	ActivateTask Verb = "activate"
	RenameTask   Verb = "rename"
	PinTask      Verb = "pin"
	CloseTask    Verb = "close"
	CancelTask   Verb = "cancel"
)

// Command is one command with what only the desktop knows of it.
type Command struct {
	Verb Verb
	// Task is the tab it names.
	Task string
	// Closed says that the desktop takes no new work, Demo that it shows
	// fixtures, and Pending that another task mutation of the desktop has not
	// ended.
	Closed  bool
	Demo    bool
	Pending bool
	// Writable says that the desktop holds the stored tasks and can change them.
	Writable bool
	// Busy says of a close that the task's page is in use or already closing.
	Busy bool
	// Ready says that the ChatGPT connection is verified, Page that the desktop
	// has its page route, and Route that the task has a page of its own.
	Ready bool
	Page  bool
	Route bool
}

// Step is one thing the desktop does, in the order it is named.
type Step string

const (
	// RemoveStep saves that the task is gone. Nothing after it may run unless
	// it is proven.
	RemoveStep Step = "remove"
	// ContextStep deletes the task's private context.
	ContextStep Step = "context"
	// RouteStep disposes of the task's page.
	RouteStep Step = "route"
	// PageStep cancels the page's own work.
	PageStep Step = "page"
)

// Steps refuses a command, or names what the desktop does for it in order. The
// refusals are answered in the order they stand here. It changes nothing: each
// change the steps make is judged again when it is asked for.
func (r Registry) Steps(c Command) ([]Step, error) {
	switch {
	case c.Closed:
		return nil, domain.ErrOperationPending
	case c.Demo:
		return nil, domain.ErrFixtures
	case c.Pending:
		return nil, domain.ErrOperationPending
	}
	_, found := r.Tab(c.Task)
	// Showing a task changes nothing of the stored ones.
	if c.Verb == ActivateTask {
		if !found {
			return nil, domain.ErrConversationMissing
		}
		return nil, nil
	}
	if !c.Writable {
		return nil, domain.ErrUnwritable
	}
	switch c.Verb {
	case CreateTask:
		switch {
		case !c.Ready:
			return nil, domain.ErrUnverified
		case !c.Page:
			return nil, domain.ErrPageless
		}
		return nil, nil
	case RenameTask, PinTask:
		if !found {
			return nil, domain.ErrConversationMissing
		}
		return nil, nil
	case CloseTask:
		switch {
		case c.Busy:
			return nil, domain.ErrOperationPending
		case !found:
			return nil, domain.ErrConversationMissing
		}
		// Private state goes only once the removal is saved.
		return []Step{RemoveStep, ContextStep, RouteStep}, nil
	case CancelTask:
		switch {
		case !found:
			return nil, domain.ErrConversationMissing
		case !c.Route:
			return nil, domain.ErrConversationMissing
		}
		return []Step{PageStep}, nil
	}
	return nil, domain.ErrConversationValue
}
