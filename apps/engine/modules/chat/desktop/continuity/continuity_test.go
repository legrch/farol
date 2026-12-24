package continuity

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// contexts is the owner; each call is answered by its field.
type contexts struct {
	ports    Ports
	replace  func(context.Context, app.ReplaceCommand) (*app.ReplaceResult, error)
	prepare  func(app.PrepareCommand) (*app.PrepareResult, error)
	confirm  error
	restored app.RestoreResult
	remove   error
	cmds     []any
}

func (c *contexts) Replace(ctx context.Context, cmd app.ReplaceCommand) (*app.ReplaceResult, error) {
	c.cmds = append(c.cmds, cmd)
	return c.replace(ctx, cmd)
}

func (c *contexts) Prepare(_ context.Context, cmd app.PrepareCommand) (*app.PrepareResult, error) {
	c.cmds = append(c.cmds, cmd)
	return c.prepare(cmd)
}

func (c *contexts) Deliver(_ context.Context, cmd app.DeliverCommand) (*app.DeliverResult, error) {
	c.cmds = append(c.cmds, cmd)
	return &app.DeliverResult{}, nil
}

func (c *contexts) Confirm(_ context.Context, cmd app.ConfirmCommand) (*app.ConfirmResult, error) {
	c.cmds = append(c.cmds, cmd)
	return &app.ConfirmResult{}, c.confirm
}

func (c *contexts) Restore(_ context.Context, cmd app.RestoreCommand) (*app.RestoreResult, error) {
	c.cmds = append(c.cmds, cmd)
	return &c.restored, nil
}

func (c *contexts) Delete(_ context.Context, cmd app.DeleteCommand) (*app.DeleteResult, error) {
	c.cmds = append(c.cmds, cmd)
	return &app.DeleteResult{}, c.remove
}

func (c *contexts) Limits(context.Context, app.LimitsQuery) (*app.LimitsResult, error) {
	return &app.LimitsResult{Limits: session.HandoffLimits{Content: 1, RetainedTail: 2, Handoff: 3, NextPrompt: 4}}, nil
}

type desktopSide struct {
	t       *testing.T
	adapter *Adapter
	owner   *contexts
}

func serve(t *testing.T) *desktopSide {
	d := &desktopSide{t: t, owner: &contexts{}}
	d.adapter = New(func(_, _ string, ports Ports) (Contexts, error) {
		d.owner.ports = ports
		return d.owner, nil
	})
	return d
}

// call sends one request as the pipe would and reads an ok body into out.
func (d *desktopSide) call(method string, body, out any) *desktop.Outcome {
	d.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		d.t.Fatal(err)
	}
	request := desktop.Request{Body: raw}
	if method != "chat.session.next" && method != "chat.session.source.read" {
		request.OperationID = "operation"
	}
	outcome, err := d.adapter.Methods()[method].Handle(context.Background(), request)
	if err != nil {
		return &desktop.Outcome{Status: "error"}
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

func TestAdapterLifetime(t *testing.T) {
	d := serve(t)
	d.want("chat.session.deliver", wire.ChatSessionDeliver{Checkpoint: "c"}, "refused", "context_session_not_open")
	var opened wire.ChatSessionOpened
	d.call("chat.session.open", wire.ChatSessionOwner{Owner: "owner", Profile: "profile"}, &opened)
	if opened != (wire.ChatSessionOpened{MaximumCheckpointContentBytes: 1, RetainedTailMaximumBytes: 2,
		MaximumHandoffBytes: 3, MaximumNextPromptCharacters: 4}) {
		t.Fatalf("%+v", opened)
	}
	d.open()
	d.want("chat.session.open", wire.ChatSessionOwner{Owner: "other", Profile: "profile"}, "refused", "context_session_owner_mismatch")
	d.want("chat.session.deliver", wire.ChatSessionDeliver{Checkpoint: "c"}, "ok", "")
	d.want("chat.session.deliver", struct{}{}, "refused", "invalid_ingress_request")

	started, release := make(chan struct{}), make(chan struct{})
	d.owner.replace = func(ctx context.Context, _ app.ReplaceCommand) (*app.ReplaceResult, error) {
		close(started)
		<-ctx.Done()
		<-release
		return nil, ctx.Err()
	}
	var job wire.ChatSessionJob
	upload := d.upload("t", "[]")
	d.call("chat.session.compact", wire.ChatSessionCompact{Thread: "t", Turn: "u", Model: "m", Boundary: "b",
		Variant: "streamed_compaction_item", Upload: upload}, &job)
	<-started
	var drained wire.ChatSessionDrained
	d.call("chat.session.drain", wire.Empty{}, &drained)
	if !drained.Open {
		t.Fatal("a compaction is open")
	}
	// After the claim no compaction starts; other calls still finish theirs.
	d.want("chat.session.compact", wire.ChatSessionCompact{Thread: "t", Turn: "u", Model: "m", Boundary: "b",
		Variant: "streamed_compaction_item", Upload: "1"}, "refused", "context_session_closing")
	d.want("chat.session.deliver", wire.ChatSessionDeliver{Checkpoint: "c"}, "ok", "")

	bound, stop := context.WithTimeout(context.Background(), time.Millisecond)
	defer stop()
	if d.adapter.Seal(bound) == nil {
		t.Fatal("a call that has not returned is not closed")
	}
	close(release)
	if err := d.adapter.Seal(context.Background()); err != nil {
		t.Fatal(err)
	}
	var next wire.ChatSessionNext
	d.call("chat.session.next", wire.Empty{}, &next)
	if next.Done == nil || next.Done.Job != job.Job || !truth(next.Done.Failed) {
		t.Fatal("a compaction ended by the close is unknown", next.Done)
	}
	d.want("chat.session.deliver", wire.ChatSessionDeliver{Checkpoint: "c"}, "refused", "context_session_closing")

	none := &desktopSide{t: t, adapter: New(nil)}
	none.want("chat.session.open", wire.ChatSessionOwner{Owner: "o", Profile: "p"}, "unavailable", "context_session_unavailable")
	var absent *Adapter
	if absent.Seal(context.Background()) != nil {
		t.Fatal("no adapter, nothing to close")
	}
}
