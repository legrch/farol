// Package continuity is the desktop adapter of the context that earlier versions
// kept of task conversations: the chat.session.* methods over the one owner of
// the context store, and the queue of what it has to tell the desktop.
//
// A refused answer says that the call changed nothing. One whose answer was lost
// may have run: what it stored stays for the next start.
package continuity

import (
	"context"
	"errors"
	"strconv"
	"sync"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Contexts is the consumer-owned view of the continuity of one provider
// profile.
type Contexts interface {
	Restore(context.Context, app.RestoreCommand) (*app.RestoreResult, error)
	Delete(context.Context, app.DeleteCommand) (*app.DeleteResult, error)
}

// Build makes the owner of one provider profile over the context store, which
// says of each durable state that it changed.
type Build func(owner, profile string, persisted func(session.Session)) (Contexts, error)

// errOpen: a call of the context owner has not returned and may still write.
var errOpen = errors.New("context_session_close_unconfirmed")

// Adapter is the desktop side of one launch's context owner.
type Adapter struct {
	// build is nil in a launch that has no state directory.
	build  Build
	queue  *queue
	stop   context.Context
	cancel context.CancelFunc

	mu            sync.Mutex
	owner         Contexts
	name, profile string
	shut          bool
	running       int
	jobs          uint64
	idle          chan struct{}
}

// New serves the context owner build makes once the desktop names itself.
func New(build Build) *Adapter {
	stop, cancel := context.WithCancel(context.Background())
	return &Adapter{build: build, queue: newQueue(), stop: stop, cancel: cancel}
}

// Methods exposes the context owner and its queue.
func (a *Adapter) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.session.open":    plain(a, "ChatSessionOwner", a.open),
		"chat.session.restore": work(a, "ChatSessionRestore", a.restore),
		"chat.session.delete":  work(a, "ChatSessionDelete", a.remove),
		"chat.session.next":    {Concurrent: true, Handle: a.next},
	}
}

func refused(code string) (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "refused", Code: code}, nil
}

func unavailable() (*envelope.Outcome, error) {
	return &envelope.Outcome{Status: "unavailable", Code: "context_session_unavailable"}, nil
}

func answer(shape string, value any) (*envelope.Outcome, error) {
	return envelope.ShapedResult(shape, value, nil)
}

// plain is a method that changes nothing durable by itself.
func plain[T any](a *Adapter, shape string, handle func(context.Context, T) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body T
		if r.OperationID == "" || envelope.DecodeBody(r, shape, &body) != nil {
			return envelope.InvalidRequest()
		}
		if a.build == nil {
			return unavailable()
		}
		return handle(ctx, body)
	}}
}

// job is one call of the context owner, under way.
type job func(context.Context, Contexts) (wire.ChatSessionDone, error)

// work is a method of the context owner: it may write and wait for the execution
// fence, so it answers with a job number at once and its result goes through the
// queue. The close waits for it.
func work[T any](a *Adapter, shape string, prepare func(T) job) envelope.Method {
	return plain(a, shape, func(_ context.Context, body T) (*envelope.Outcome, error) {
		owner, code := a.enter()
		if code != "" {
			return refused(code)
		}
		run, id := prepare(body), a.number()
		go func() {
			defer a.leave()
			done, err := run(a.stop, owner)
			if err != nil {
				// What the call did is not known.
				yes := true
				done = wire.ChatSessionDone{Failed: &yes}
			}
			done.Job = id
			a.queue.done(done)
		}()
		return answer("ChatSessionJob", wire.ChatSessionJob{Job: id})
	})
}

func (a *Adapter) number() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.jobs++
	return strconv.FormatUint(a.jobs, 10)
}

func (a *Adapter) enter() (Contexts, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.owner == nil:
		return nil, "context_session_not_open"
	case a.shut:
		return nil, "context_session_closing"
	}
	a.running++
	return a.owner, ""
}

func (a *Adapter) leave() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.running--
	if a.shut && a.running == 0 {
		close(a.idle)
	}
}

// open names the provider profile whose contexts this launch owns.
func (a *Adapter) open(_ context.Context, body wire.ChatSessionOwner) (*envelope.Outcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.shut {
		return refused("context_session_closing")
	}
	if a.owner == nil {
		owner, err := a.build(body.Owner, body.Profile, a.persisted)
		if err != nil {
			return refused("context_session_open_failed")
		}
		a.owner, a.name, a.profile = owner, body.Owner, body.Profile
	}
	if a.name != body.Owner || a.profile != body.Profile {
		return refused("context_session_owner_mismatch")
	}
	return answer("Empty", wire.Empty{})
}

func (a *Adapter) persisted(s session.Session) {
	a.queue.show(view(s.Binding.TaskID, app.ViewOf(s)))
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func view(task string, v app.View) wire.ChatSessionView {
	return wire.ChatSessionView{Task: task, Epoch: decimal(v.Epoch), Phase: string(v.Phase),
		Source: optional(string(v.Source)), Code: optional(v.Code)}
}

func (a *Adapter) next(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.Empty
	if !envelope.DecodeRead(r, "Empty", &body) {
		return envelope.InvalidRequest()
	}
	if a.build == nil {
		return unavailable()
	}
	item, busy := a.queue.take(ctx)
	if busy {
		return refused("context_next_busy")
	}
	return answer("ChatSessionNext", item)
}

// Seal refuses further calls, ends the wait of the poll and waits for the calls
// under way. It is safe to repeat.
func (a *Adapter) Seal(ctx context.Context) error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	if !a.shut {
		a.shut, a.idle = true, make(chan struct{})
		if a.running == 0 {
			close(a.idle)
		}
	}
	idle := a.idle
	a.mu.Unlock()
	a.cancel()
	a.queue.quiesce()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return errOpen
	}
}
