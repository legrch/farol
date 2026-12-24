// Package continuity is the desktop adapter of the context of task
// conversations: the chat.session.* methods over the one owner of the
// context store, and the queue that owner asks the desktop's pages, execution
// fence and host codec through.
//
// A refused answer says that the call changed nothing. A compaction whose
// answer was lost may have run: what it stored stays, a recorded summary is
// only observed and its fence stays raised.
package continuity

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Contexts is the consumer-owned view of the continuity of one provider
// profile.
type Contexts interface {
	Replace(context.Context, app.ReplaceCommand) (*app.ReplaceResult, error)
	Prepare(context.Context, app.PrepareCommand) (*app.PrepareResult, error)
	Deliver(context.Context, app.DeliverCommand) (*app.DeliverResult, error)
	Confirm(context.Context, app.ConfirmCommand) (*app.ConfirmResult, error)
	Restore(context.Context, app.RestoreCommand) (*app.RestoreResult, error)
	Delete(context.Context, app.DeleteCommand) (*app.DeleteResult, error)
	Limits(context.Context, app.LimitsQuery) (*app.LimitsResult, error)
}

// Ports are what the desktop answers for the owner it is given to.
type Ports struct {
	Pages     client.ContextPages
	Codec     client.ContextCodec
	Persisted func(session.Session)
}

// errOpen: a call of the context owner has not returned and may still write.
var errOpen = errors.New("context_session_close_unconfirmed")

// Build makes the owner of one provider profile over the context store.
type Build func(owner, profile string, ports Ports) (Contexts, error)

// Adapter is the desktop side of one launch's context owner.
type Adapter struct {
	// build is nil in a launch that has no state directory.
	build   Build
	queue   *queue
	uploads *uploads
	stop    context.Context
	cancel  context.CancelFunc

	mu             sync.Mutex
	owner          Contexts
	name, profile  string
	draining, shut bool
	running        int
	jobs           uint64
	idle           chan struct{}
}

// New serves the context owner build makes once the desktop names itself.
func New(build Build) *Adapter {
	stop, cancel := context.WithCancel(context.Background())
	return &Adapter{build: build, queue: newQueue(), uploads: newUploads(), stop: stop, cancel: cancel}
}

// Methods exposes the context owner and its queue.
func (a *Adapter) Methods() map[string]envelope.Method {
	return map[string]envelope.Method{
		"chat.session.open":        plain(a, "ChatSessionOwner", false, a.open),
		"chat.session.source.open": plain(a, "ChatSessionSource", false, a.source),
		"chat.session.source.part": plain(a, "ChatSessionPart", false, a.sourcePart),
		"chat.session.source.read": read(a, "ChatSessionRead", a.sourceRead),
		"chat.session.compact":     work(a, "ChatSessionCompact", true, a.compact),
		"chat.session.prepare":     work(a, "ChatSessionPrepare", false, a.prepare),
		"chat.session.deliver":     plain(a, "ChatSessionDeliver", true, a.deliver),
		"chat.session.confirm":     work(a, "ChatSessionConfirm", false, a.confirm),
		"chat.session.restore":     work(a, "ChatSessionRestore", false, a.restore),
		"chat.session.delete":      work(a, "ChatSessionDelete", false, a.remove),
		"chat.session.drain":       plain(a, "Empty", false, a.drain),
		"chat.session.next":        {Concurrent: true, Handle: a.next},
		"chat.session.note":        plain(a, "ChatSessionNote", true, a.note),
		"chat.session.answer":      plain(a, "ChatSessionAnswer", false, a.reply),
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
func plain[T any](a *Adapter, shape string, waits bool, handle func(context.Context, T) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Concurrent: waits, Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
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

func read[T any](a *Adapter, shape string, handle func(context.Context, T) (*envelope.Outcome, error)) envelope.Method {
	return envelope.Method{Handle: func(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
		var body T
		if !envelope.DecodeRead(r, shape, &body) {
			return envelope.InvalidRequest()
		}
		if a.build == nil {
			return unavailable()
		}
		return handle(ctx, body)
	}}
}

// job is one call of the context owner, under way. It reads what it needs of the
// pipe before it starts, or refuses with a code.
type job func(context.Context, Contexts) (wire.ChatSessionDone, error)

// work is a method of the context owner: it may write and wait for the desktop
// for as long as a turn of a page, so it answers with a job number at once and
// its result goes through the queue. The close waits for it. compaction says
// that it may start one, which a drain refuses.
func work[T any](a *Adapter, shape string, compaction bool, prepare func(T) (job, string)) envelope.Method {
	return plain(a, shape, false, func(_ context.Context, body T) (*envelope.Outcome, error) {
		owner, code := a.enter(compaction)
		if code != "" {
			return refused(code)
		}
		run, code := prepare(body)
		if code != "" {
			a.leave()
			return refused(code)
		}
		id := a.number()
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

func (a *Adapter) enter(compaction bool) (Contexts, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.owner == nil:
		return nil, "context_session_not_open"
	case a.shut || (compaction && a.draining):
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
func (a *Adapter) open(ctx context.Context, body wire.ChatSessionOwner) (*envelope.Outcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.shut {
		return refused("context_session_closing")
	}
	if a.owner == nil {
		pages := desk{queue: a.queue, uploads: a.uploads, stop: a.stop}
		owner, err := a.build(body.Owner, body.Profile, Ports{Pages: pages, Codec: pages, Persisted: a.persisted})
		if err != nil {
			return refused("context_session_open_failed")
		}
		a.owner, a.name, a.profile = owner, body.Owner, body.Profile
	}
	if a.name != body.Owner || a.profile != body.Profile {
		return refused("context_session_owner_mismatch")
	}
	result, err := a.owner.Limits(ctx, app.LimitsQuery{})
	if err != nil {
		return refused("context_session_open_failed")
	}
	limits := result.Limits
	return answer("ChatSessionOpened", wire.ChatSessionOpened{
		MaximumCheckpointContentBytes: uint32(limits.Content),
		RetainedTailMaximumBytes:      uint32(limits.RetainedTail),
		MaximumHandoffBytes:           uint32(limits.Handoff),
		MaximumNextPromptCharacters:   uint32(limits.NextPrompt),
	})
}

func (a *Adapter) persisted(s session.Session) {
	a.queue.show(view(s.Binding.TaskID, app.ViewOf(s)))
}

func view(task string, v app.View) wire.ChatSessionView {
	return wire.ChatSessionView{Task: task, Epoch: decimal(v.Epoch), Phase: string(v.Phase),
		Source: optional(string(v.Source)), Code: optional(v.Code)}
}

func (a *Adapter) source(_ context.Context, body wire.ChatSessionSource) (*envelope.Outcome, error) {
	id, ok := a.uploads.open(body.Key, int(body.Length), body.Sha256)
	if !ok {
		return refused("context_upload_refused")
	}
	return answer("ChatSessionUpload", wire.ChatSessionUpload{Upload: id})
}

func (a *Adapter) sourcePart(_ context.Context, body wire.ChatSessionPart) (*envelope.Outcome, error) {
	data, err := base64.StdEncoding.DecodeString(body.Data)
	if err != nil || !a.uploads.part(body.Upload, body.Index, data) {
		return refused("context_upload_refused")
	}
	return answer("Empty", wire.Empty{})
}

func (a *Adapter) sourceRead(_ context.Context, body wire.ChatSessionRead) (*envelope.Outcome, error) {
	data, ok := a.queue.part(body.Ask, body.Index)
	if !ok {
		return refused("context_ask_unknown")
	}
	return answer("ChatSessionData", wire.ChatSessionData{Data: base64.StdEncoding.EncodeToString(data)})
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

// note records what a page says of a submit before it goes on. Only an ok
// answer lets it.
func (a *Adapter) note(_ context.Context, body wire.ChatSessionNote) (*envelope.Outcome, error) {
	err := a.queue.noted(body.Ask, client.PageTurn{UserID: text(body.UserId), AssistantID: text(body.AssistantId), URL: text(body.Url)})
	switch {
	case errors.Is(err, errLost):
		return refused("context_ask_unknown")
	case err != nil && failure.Of(err) == failure.Unknown:
		return &envelope.Outcome{Status: "unknown", Code: "context_note_unconfirmed"}, nil
	case err != nil:
		return refused("context_note_refused")
	}
	return answer("Empty", wire.Empty{})
}

func (a *Adapter) reply(_ context.Context, body wire.ChatSessionAnswer) (*envelope.Outcome, error) {
	if !a.queue.reply(body) {
		return refused("context_ask_unknown")
	}
	return answer("Empty", wire.Empty{})
}

// Seal refuses further calls, ends every wait on the desktop and waits for the
// calls under way. What was still open stays unknown with its fence raised. It
// is safe to repeat.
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
	a.uploads.clear()
	select {
	case <-idle:
		return nil
	case <-ctx.Done():
		return errOpen
	}
}
