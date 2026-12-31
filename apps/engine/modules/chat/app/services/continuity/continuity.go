package continuity

// Continuity of the ChatGPT conversations that earlier versions compacted for a
// Codex host. What they stored is restored at a start and deleted with its task;
// nothing is compacted any more. Calls about one task run one at a time; tasks
// do not wait for each other.

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/app/port/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

type failureCode string

func (c failureCode) Error() string { return string(c) }

const (
	optionsInvalid failureCode = "CODEX_CONTEXT_CONTINUITY_OPTIONS_INVALID"
	requestInvalid failureCode = "HOST_COMPACTION_REQUEST_INVALID"
)

// The names under which earlier versions stored contexts. They are part of the
// key of every stored context: a changed one loses it.
const (
	StoredOwner   = "owner-desktop"
	StoredProfile = "profile-isolated-farol"
	storedModel   = "chatgpt"
)

const (
	// contentBytes bounds a checkpoint's content.
	contentBytes = 256 * 1024
	nameLimit    = 160
)

// ContinuityDependencies are what continuity needs of the outside.
type ContinuityDependencies struct {
	Owner, Profile string
	Store          repo.ContextStore
	// Tasks and Fences serve a start and the close of a task.
	Tasks  repo.ContextTasks
	Fences client.ContextFences
	Engine client.ContextEngine
	Clock  clock.Clock
	IDs    client.ContextIDs
	// Gate is this continuity's own: nothing outside the process is called
	// under it.
	Gate owner.Gate
	// Persisted, when set, hears of each durable state.
	Persisted func(session.Session)
	// Records, when set, keeps what a start concluded.
	Records repo.ContextRecoveries
}

// Continuity owns the contexts of one provider profile.
type Continuity struct {
	deps       ContinuityDependencies
	compaction *compaction
	// turns lives as long as the process.
	turns map[string]chan struct{}
}

func NewContinuity(deps ContinuityDependencies) (*Continuity, error) {
	if !session.Named(deps.Owner) || !session.Named(deps.Profile) {
		return nil, optionsInvalid
	}
	return &Continuity{deps: deps, turns: map[string]chan struct{}{}, compaction: newCompaction(compactionDependencies{
		Store: deps.Store, Summarizer: adapter{deps}, Clock: deps.Clock, IDs: deps.IDs,
		MaximumContent: contentBytes, Persisted: deps.Persisted,
	})}, nil
}

// lane holds one call about a task at a time.
func (c *Continuity) lane(task string) chan struct{} {
	c.deps.Gate.Lock()
	defer c.deps.Gate.Unlock()
	held := c.turns[task]
	if held == nil {
		held = make(chan struct{}, 1)
		c.turns[task] = held
	}
	return held
}

// idle is the end of a call that runs only when no other call about the task
// does, or false.
func (c *Continuity) idle(task string) (func(), bool) {
	held := c.lane(task)
	select {
	case held <- struct{}{}:
		return func() { <-held }, true
	default:
		return nil, false
	}
}

// turn waits until no other call about the task runs, and returns its end.
func (c *Continuity) turn(ctx context.Context, task string) (func(), error) {
	held := c.lane(task)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case held <- struct{}{}:
		return func() { <-held }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// bounded reports whether each is a name the records can hold.
func bounded(names ...string) bool {
	for _, name := range names {
		if _, ok := session.Text(name, nameLimit); !ok {
			return false
		}
	}
	return true
}

// binding is the context of one thread: the thread is the task and the session.
func (c *Continuity) binding(threadID, modelID string) session.Binding {
	return session.ThreadBinding(c.deps.Owner, c.deps.Profile, threadID, modelID)
}

// settle settles the compaction a thread is left in, if it can be, so that
// what comes next meets a phase with a rule of its own.
func (c *Continuity) settle(ctx context.Context, binding session.Binding) {
	current, found, err := c.deps.Store.Load(ctx, binding)
	if ask, ok := current.SummaryAsk(); err == nil && found && ok && ask.Binding == binding {
		c.compaction.settle(ctx, compactCommand(ask))
	}
}
