package registry

import (
	"errors"
	"unicode/utf16"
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
	// AgentTask starts or rejoins a native Agent; its own checks follow.
	AgentTask Verb = "agent"
	// ThreadTurn admits the page of a Codex host thread's turn.
	ThreadTurn Verb = "thread"
)

// Turning is what the desktop sees of the turn Go runs for a task's thread.
type Turning string

const (
	TurnNone      Turning = "none"
	TurnAdmitting Turning = "admitting"
	TurnRunning   Turning = "running"
)

// Command is one command with what only the desktop knows of it.
type Command struct {
	Verb Verb
	// Task is the task it names; a thread is its own task.
	Task string
	// Closed says that the desktop takes no new work, Demo that it shows
	// fixtures, and Pending that another task mutation of the desktop has not
	// ended.
	Closed, Demo, Pending bool
	// Writable says that the desktop holds the stored tasks and can change them.
	Writable bool
	// Busy says of a close that the task's page is in use or already closing.
	Busy bool
	// Ready says that the ChatGPT connection is verified, Page that the desktop
	// has its page route, and Route that the task has a page of its own.
	Ready, Page, Route bool
	// Closing says of a thread's turn that its task is being closed, Surface
	// that its page is open already.
	Closing, Surface bool
	Turn             Turning
}

// Step is one thing the desktop does, in the order it is named.
type Step string

const (
	// RemoveStep saves that the task is gone. Nothing after it may run unless
	// it is proven.
	RemoveStep Step = "remove"
	// InputStep removes the Agent input the desktop keeps for the task.
	InputStep Step = "input"
	// ContextStep deletes the task's private context.
	ContextStep Step = "context"
	// RouteStep disposes of the task's page.
	RouteStep Step = "route"
	// OpenStep makes the page of a thread's first turn.
	OpenStep Step = "open"
	// SurfaceStep runs a thread's turn on the page it has.
	SurfaceStep Step = "surface"
	// AgentStep stops the task's native Agent.
	AgentStep Step = "agent"
	// TurnStep cancels the turn Go runs; PageStep the page's own work.
	TurnStep Step = "turn"
	PageStep Step = "page"
)

// The refusals of a command that no change of the tasks makes. ErrMissing and
// ErrBusy are those of the changes themselves.
var (
	ErrPending    = errors.New("TASK_OPERATION_IN_PROGRESS")
	ErrFixtures   = errors.New("TASKS_UNAVAILABLE")
	ErrUnwritable = errors.New("TASK_STATE_UNAVAILABLE")
	ErrUnverified = errors.New("CHATGPT_CONNECTION_NOT_VERIFIED")
	ErrPageless   = errors.New("TASK_ROUTE_UNAVAILABLE")
	ErrUnbound    = errors.New("TASK_CANCEL_NOT_YET_BOUND")
	ErrClosing    = errors.New("TASK_CLOSING")
	ErrClaimed    = errors.New("TASK_ROUTE_BUSY")
	ErrIdentity   = errors.New("TASK_IDENTITY_INVALID")
)

// Steps refuses a command, or names what the desktop does for it in order. The
// refusals are answered in the order they stand here. It changes nothing: each
// change the steps make is judged again when it is asked for.
func (r Registry) Steps(c Command) ([]Step, error) {
	if c.Verb == ThreadTurn {
		return r.thread(c)
	}
	switch {
	case c.Closed:
		return nil, ErrPending
	case c.Demo:
		return nil, ErrFixtures
	case c.Pending:
		return nil, ErrPending
	}
	task, found := r.Task(c.Task)
	// Showing a task changes nothing of the stored ones.
	if c.Verb == ActivateTask {
		if !found {
			return nil, ErrMissing
		}
		return nil, nil
	}
	if !c.Writable {
		return nil, ErrUnwritable
	}
	switch c.Verb {
	case AgentTask:
		return nil, nil
	case CreateTask:
		switch {
		case !c.Ready:
			return nil, ErrUnverified
		case !c.Page:
			return nil, ErrPageless
		}
		return nil, nil
	case RenameTask, PinTask:
		if !found {
			return nil, ErrMissing
		}
		return nil, nil
	case CloseTask:
		switch {
		case task.Agent.pending():
			return nil, ErrBusy
		case c.Busy:
			return nil, ErrPending
		case !found:
			return nil, ErrMissing
		}
		// Private state goes only once the removal is saved.
		return []Step{RemoveStep, InputStep, ContextStep, RouteStep}, nil
	case CancelTask:
		switch {
		case !found:
			return nil, ErrMissing
		case task.Agent.Presence == Reported && task.Agent.Phase == AgentRunning:
			return []Step{AgentStep}, nil
		case task.Agent.pending():
			return nil, ErrBusy
		case !c.Route:
			return nil, ErrMissing
		case c.Turn == TurnAdmitting:
			// Which turn is being admitted is not known, so none can be named.
			return nil, ErrUnbound
		case c.Turn == TurnRunning:
			return []Step{TurnStep}, nil
		}
		return []Step{PageStep}, nil
	}
	return nil, ErrValue
}

// identityLimit bounds a thread's identity, counted as the desktop counts text.
const identityLimit = 120

// thread admits the page of a Codex host thread's turn. A thread that is not a
// live task starts from nothing: what a closed task left under its identity is
// removed first, and while it cannot be, the turn is refused.
func (r Registry) thread(c Command) ([]Step, error) {
	switch {
	case c.Closing:
		return nil, ErrClosing
	case !c.Writable:
		return nil, ErrUnwritable
	case c.Surface:
		return []Step{SurfaceStep}, nil
	case c.Pending:
		return nil, ErrClaimed
	case !c.Ready:
		return nil, ErrUnverified
	}
	if units := len(utf16.Encode([]rune(c.Task))); units < 1 || units > identityLimit {
		return nil, ErrIdentity
	}
	if _, live := r.Task(c.Task); live {
		return []Step{OpenStep}, nil
	}
	return []Step{InputStep, ContextStep, OpenStep}, nil
}
