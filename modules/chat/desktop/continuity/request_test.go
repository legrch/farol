package continuity

import (
	"context"
	"encoding/base64"
	"errors"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	app "github.com/legrch/farol/modules/chat/app/services/session"
	"github.com/legrch/farol/modules/chat/domain/session"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
	"github.com/legrch/farol/transport/desktop"
)

func (d *desktopSide) upload(key, data string) string {
	d.t.Helper()
	var opened wire.ChatSessionUpload
	d.call("chat.session.source.open", wire.ChatSessionSource{Key: key, Length: uint32(len(data)), Sha256: sum([]byte(data))}, &opened)
	d.call("chat.session.source.part", wire.ChatSessionPart{Upload: opened.Upload, Data: base64.StdEncoding.EncodeToString([]byte(data))}, &wire.Empty{})
	return opened.Upload
}

func (d *desktopSide) compact(history string) *desktop.Outcome {
	d.t.Helper()
	return d.call("chat.session.compact", wire.ChatSessionCompact{Thread: "t", Turn: "u", Model: "m", Boundary: "b",
		Variant: "streamed_compaction_item", Upload: d.upload("t", history)}, nil)
}

func TestCompaction(t *testing.T) {
	d := serve(t)
	d.open()
	d.owner.replace = func(context.Context, app.ReplaceCommand) (*app.ReplaceResult, error) {
		return &app.ReplaceResult{Replacement: session.Object{{Name: "k", Value: "v"}}}, nil
	}
	got := d.compact(`[{"b":1,"a":2}]`)
	cmd := d.owner.cmds[0].(app.ReplaceCommand).Compaction
	if got.Status != "ok" || cmd.ThreadID != "t" || cmd.SourceBoundary != "b" ||
		string(session.Encode(cmd.History)) != `[{"b":1,"a":2}]` {
		t.Fatal(got, cmd)
	}
	for _, history := range []string{"{}", "not json"} {
		if got := d.compact(history); got.Code != "context_upload_refused" {
			t.Fatal(history, got)
		}
	}
	d.want("chat.session.compact", wire.ChatSessionCompact{Thread: "t", Turn: "u", Model: "m", Boundary: "b",
		Variant: "streamed_compaction_item", Upload: "99"}, "refused", "context_upload_refused")
	if len(d.owner.cmds) != 1 {
		t.Fatal("a bad upload reaches no owner", d.owner.cmds)
	}
	d.owner.replace = func(context.Context, app.ReplaceCommand) (*app.ReplaceResult, error) { return nil, app.SourceChanged }
	var compacted wire.ChatSessionCompacted
	d.call("chat.session.compact", wire.ChatSessionCompact{Thread: "t", Turn: "u", Model: "m", Boundary: "b",
		Variant: "streamed_compaction_item", Upload: d.upload("t", "[]")}, &compacted)
	if text(compacted.Code) != string(app.SourceChanged) || compacted.Checkpoint != nil {
		t.Fatal(compacted)
	}

	d.owner.prepare = func(app.PrepareCommand) (*app.PrepareResult, error) {
		return &app.PrepareResult{CheckpointID: "c"}, nil
	}
	code := string(app.CheckpointNotFound)
	var prepared wire.ChatSessionPrepared
	d.call("chat.session.prepare", wire.ChatSessionPrepare{Thread: "t", Turn: "u", Model: "m", Code: &code}, &prepared)
	last := d.owner.cmds[len(d.owner.cmds)-1].(app.PrepareCommand)
	if text(prepared.CheckpointId) != "c" || !last.Gone || last.Replay.Code != code {
		t.Fatal(prepared, last)
	}
	// A checkpoint Go cannot read admits no turn.
	origin, bad := "streamed_compaction_item", base64.StdEncoding.EncodeToString([]byte(`{}`))
	calls := len(d.owner.cmds)
	prepared = wire.ChatSessionPrepared{}
	d.call("chat.session.prepare", wire.ChatSessionPrepare{Thread: "t", Turn: "u", Model: "m", Live: true, Origin: &origin, Checkpoint: &bad}, &prepared)
	if text(prepared.Code) != string(app.CheckpointInvalid) || len(d.owner.cmds) != calls {
		t.Fatal(prepared)
	}

	d.owner.confirm = app.ReconciliationFailed
	var confirmed wire.ChatSessionConfirmed
	d.call("chat.session.confirm", wire.ChatSessionConfirm{Thread: "t", Turn: "u", Model: "m", Signal: "thread_compacted"}, &confirmed)
	if text(confirmed.Code) != string(app.ReconciliationFailed) {
		t.Fatal(confirmed)
	}
	d.owner.confirm = errors.New("given up")
	d.want("chat.session.confirm", wire.ChatSessionConfirm{Thread: "t", Turn: "u", Model: "m", Signal: "thread_compacted"}, "error", "")

	d.owner.restored = app.RestoreResult{
		Views: []app.TaskView{{TaskID: "t", View: app.View{Epoch: 2, Phase: session.Active, Source: session.CanonicalHistory}}},
		Swept: []string{"old"}, Fence: app.RecoverResult{Status: app.FenceReconciled, Unresolved: 3},
	}
	var restored wire.ChatSessionRestored
	d.call("chat.session.restore", wire.ChatSessionRestore{Tasks: []wire.ChatSessionTask{{Task: "t"}}, Loaded: true, Model: "m"}, &restored)
	cmdr := d.owner.cmds[len(d.owner.cmds)-1].(app.RestoreCommand)
	if !cmdr.Loaded || cmdr.Tasks[0] != "t" || restored.Unresolved != 3 || restored.Views[0].Epoch != "2" || restored.Swept[0].Task != "old" {
		t.Fatal(restored, cmdr)
	}

	for _, c := range []struct {
		err          error
		status, code string
	}{
		{nil, "ok", ""},
		{failure.New(failure.Refused, "CONTEXT_PUBLICATION_TASK_RETAINED"), "refused", "context_delete_refused"},
		{failure.New(failure.Unknown, "X"), "unknown", "context_delete_unconfirmed"},
	} {
		d.owner.remove = c.err
		d.want("chat.session.delete", wire.ChatSessionDelete{Task: "t", Model: "m"}, c.status, c.code)
	}
}
