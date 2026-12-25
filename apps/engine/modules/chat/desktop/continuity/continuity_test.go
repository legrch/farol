package continuity

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// contexts is the owner: its restore is a function, its delete answers remove.
type contexts struct {
	persisted func(session.Session)
	restore   func(context.Context, app.RestoreCommand) (*app.RestoreResult, error)
	remove    error
	deleted   []app.DeleteCommand
}

func (c *contexts) Restore(ctx context.Context, cmd app.RestoreCommand) (*app.RestoreResult, error) {
	return c.restore(ctx, cmd)
}

func (c *contexts) Delete(_ context.Context, cmd app.DeleteCommand) (*app.DeleteResult, error) {
	c.deleted = append(c.deleted, cmd)
	return &app.DeleteResult{}, c.remove
}

type desktopSide struct {
	t       *testing.T
	adapter *Adapter
	owner   *contexts
}

func serve(t *testing.T) *desktopSide {
	d := &desktopSide{t: t, owner: &contexts{}}
	d.adapter = New(func(_, _ string, persisted func(session.Session)) (Contexts, error) {
		d.owner.persisted = persisted
		return d.owner, nil
	})
	return d
}

// call sends one request as the pipe would and reads an ok body into out.
func (d *desktopSide) call(method string, body, out any) *envelope.Outcome {
	d.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		d.t.Fatal(err)
	}
	request := envelope.Request{Body: raw}
	if method != "chat.session.next" {
		request.OperationID = "operation"
	}
	outcome, err := d.adapter.Methods()[method].Handle(context.Background(), request)
	if err != nil {
		d.t.Fatal(method, err)
	}
	if out != nil {
		data, _ := json.Marshal(outcome.Data)
		if outcome.Status != "ok" || json.Unmarshal(data, out) != nil {
			d.t.Fatal(method, outcome.Status, outcome.Code)
		}
	}
	return outcome
}

func (d *desktopSide) want(method string, body any, status, code string) {
	d.t.Helper()
	if got := d.call(method, body, nil); got.Status != status || got.Code != code {
		d.t.Fatal(method, got.Status, got.Code)
	}
}

func (d *desktopSide) open() {
	d.t.Helper()
	d.want("chat.session.open", wire.ChatSessionOwner{Owner: "owner", Profile: "profile"}, "ok", "")
}

func (d *desktopSide) next() wire.ChatSessionNext {
	d.t.Helper()
	var item wire.ChatSessionNext
	d.call("chat.session.next", wire.Empty{}, &item)
	return item
}

// result starts a job and takes its result from the queue.
func (d *desktopSide) result(method string, body any) wire.ChatSessionDone {
	d.t.Helper()
	var started wire.ChatSessionJob
	d.call(method, body, &started)
	item := d.next()
	if item.Done == nil || item.Done.Job != started.Job {
		d.t.Fatalf("job %s: %+v", started.Job, item)
	}
	return *item.Done
}

var gone = wire.ChatSessionDelete{Task: "task", Model: "model"}

func TestTheDesktopNamesTheOwnerOnce(t *testing.T) {
	d := serve(t)
	d.want("chat.session.delete", gone, "refused", "context_session_not_open")
	d.open()
	d.open()
	d.want("chat.session.open", wire.ChatSessionOwner{Owner: "other", Profile: "profile"}, "refused", "context_session_owner_mismatch")
	d.want("chat.session.open", wire.ChatSessionOwner{Owner: "owner", Profile: "other"}, "refused", "context_session_owner_mismatch")
	d.want("chat.session.delete", struct{}{}, "refused", "invalid_ingress_request")
	if len(d.owner.deleted) != 0 {
		t.Fatal("a call without a body reached the owner", d.owner.deleted)
	}
}

func TestAnOwnerThatCannotBeBuiltIsNotOpen(t *testing.T) {
	d := &desktopSide{t: t, adapter: New(func(string, string, func(session.Session)) (Contexts, error) { return nil, errors.New("disk") })}
	d.want("chat.session.open", wire.ChatSessionOwner{Owner: "owner", Profile: "profile"}, "refused", "context_session_open_failed")
	d.want("chat.session.delete", gone, "refused", "context_session_not_open")
}

func TestALaunchWithoutAStateDirectoryHasNoContexts(t *testing.T) {
	d := &desktopSide{t: t, adapter: New(nil)}
	d.want("chat.session.open", wire.ChatSessionOwner{Owner: "owner", Profile: "profile"}, "unavailable", "context_session_unavailable")
	d.want("chat.session.next", wire.Empty{}, "unavailable", "context_session_unavailable")
	var absent *Adapter
	if absent.Seal(context.Background()) != nil {
		t.Fatal("no adapter, nothing to close")
	}
}

func TestADurableStateIsShown(t *testing.T) {
	d := serve(t)
	d.open()
	code := "CONTEXT_BLOCKED"
	d.owner.persisted(session.Session{Binding: session.Binding{TaskID: "task"}, Epoch: 3, Phase: session.Blocked, BlockedCode: &code})
	item := d.next()
	if item.View == nil || item.View.Task != "task" || item.View.Epoch != "3" || item.View.Phase != "blocked" ||
		item.View.Source != nil || item.View.Code == nil || *item.View.Code != code {
		t.Fatalf("%+v", item.View)
	}
}

func TestTheCloseWaitsForACallUnderWay(t *testing.T) {
	d := serve(t)
	d.open()
	started, release := make(chan struct{}), make(chan struct{})
	d.owner.restore = func(ctx context.Context, _ app.RestoreCommand) (*app.RestoreResult, error) {
		close(started)
		<-ctx.Done()
		<-release
		return nil, ctx.Err()
	}
	var job wire.ChatSessionJob
	d.call("chat.session.restore", wire.ChatSessionRestore{Tasks: []wire.ChatSessionTask{}, Model: "model"}, &job)
	<-started

	bound, stop := context.WithTimeout(context.Background(), time.Millisecond)
	defer stop()
	if d.adapter.Seal(bound) == nil {
		t.Fatal("a call that has not returned is not closed")
	}
	d.want("chat.session.delete", gone, "refused", "context_session_closing")
	d.want("chat.session.open", wire.ChatSessionOwner{Owner: "owner", Profile: "profile"}, "refused", "context_session_closing")
	close(release)
	for range 2 {
		if err := d.adapter.Seal(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// What the call did is not known.
	item := d.next()
	if item.Done == nil || item.Done.Job != job.Job || item.Done.Failed == nil || !*item.Done.Failed {
		t.Fatalf("a call ended by the close: %+v", item.Done)
	}
}
