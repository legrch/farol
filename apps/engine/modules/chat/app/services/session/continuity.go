package session

// Continuity of the ChatGPT conversations that earlier versions compacted for a
// Codex host. What they stored is restored at a start and deleted with its task;
// nothing is compacted any more. Calls about one task run one at a time; tasks
// do not wait for each other.

import (
	"context"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	OptionsInvalid Code = "CODEX_CONTEXT_CONTINUITY_OPTIONS_INVALID"
	RequestInvalid Code = "HOST_COMPACTION_REQUEST_INVALID"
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
	Clock  client.ContextClock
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
	compaction *Compaction
	// turns lives as long as the process.
	turns map[string]chan struct{}
}

func NewContinuity(deps ContinuityDependencies) (*Continuity, error) {
	if !session.Named(deps.Owner) || !session.Named(deps.Profile) {
		return nil, OptionsInvalid
	}
	return &Continuity{deps: deps, turns: map[string]chan struct{}{}, compaction: NewCompaction(CompactionDependencies{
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
	mode := modelID[strings.LastIndexByte(modelID, '/')+1:]
	if !session.Named(mode) {
		mode = "default"
	}
	return session.Binding{
		OwnerID: c.deps.Owner, TaskID: threadID, HostThreadID: threadID, SessionID: threadID,
		ProviderProfileID: c.deps.Profile, ModelID: modelID, Mode: mode,
	}
}

// settle settles the compaction a thread is left in, if it can be, so that
// what comes next meets a phase with a rule of its own.
func (c *Continuity) settle(ctx context.Context, binding session.Binding) {
	current, found, err := c.deps.Store.Load(ctx, binding)
	if err == nil && found && current.Binding == binding && current.Operation != nil {
		c.compaction.Settle(ctx, CompactCommand{Binding: binding, Request: current.Operation.Request})
	}
}
