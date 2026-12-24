package continuity

import (
	"context"
	"encoding/base64"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	app "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// contentBytes bounds the content of a checkpoint the host sends back.
const contentBytes = 256 * 1024

func decimal(value int64) string { return strconv.FormatInt(value, 10) }

// classified is the code of a compaction refusal the host is told. Anything
// else stays an error, which the server reports as unknown.
func classified(err error) (string, error) {
	var code app.Code
	if errors.As(err, &code) {
		return string(code), nil
	}
	return "", err
}

// compact replaces the history of a thread. The history arrives as an upload of
// the thread; a missing or wrong one is refused before anything is read.
func (a *Adapter) compact(body wire.ChatSessionCompact) (job, string) {
	data, ok := a.uploads.take(body.Upload, body.Thread)
	if !ok {
		return nil, "context_upload_refused"
	}
	value, ok := session.Parse(data)
	history, list := value.([]any)
	if !ok || !list {
		return nil, "context_upload_refused"
	}
	return func(ctx context.Context, owner Contexts) (wire.ChatSessionDone, error) {
		var out wire.ChatSessionCompacted
		result, err := owner.Replace(ctx, app.ReplaceCommand{Compaction: session.HostCompaction{
			Variant: session.Variant(body.Variant), ThreadID: body.Thread, TurnID: body.Turn, ModelID: body.Model,
			SourceBoundary: body.Boundary, History: history,
		}})
		if err != nil {
			code, err := classified(err)
			out.Code = &code
			return wire.ChatSessionDone{Compacted: &out}, err
		}
		out.Checkpoint = spelled(result.Replacement)
		return wire.ChatSessionDone{Compacted: &out}, nil
	}, ""
}

// replay reads what a turn's input says of the compaction it carries.
func replay(body wire.ChatSessionPrepare) (session.Replay, bool) {
	out := session.Replay{Code: text(body.Code), Origin: session.Variant(text(body.Origin))}
	if out.Code != "" {
		return out, true
	}
	data, err := base64.StdEncoding.DecodeString(text(body.Checkpoint))
	if err != nil {
		return out, false
	}
	value, ok := session.Parse(data)
	if !ok {
		return out, false
	}
	out.Checkpoint, err = session.ValidateEnvelope(value, contentBytes)
	return out, err == nil && out.Origin != ""
}

func (a *Adapter) prepare(body wire.ChatSessionPrepare) (job, string) {
	sent, readable := replay(body)
	return func(ctx context.Context, owner Contexts) (wire.ChatSessionDone, error) {
		var out wire.ChatSessionPrepared
		done := wire.ChatSessionDone{Prepared: &out}
		if !readable {
			// A checkpoint Go cannot read admits no turn.
			code := string(app.CheckpointInvalid)
			out.Code = &code
			return done, nil
		}
		result, err := owner.Prepare(ctx, app.PrepareCommand{
			ThreadID: body.Thread, TurnID: body.Turn, ModelID: body.Model, Replay: sent, Gone: !body.Live,
		})
		if err != nil {
			code, err := classified(err)
			out.Code = &code
			return done, err
		}
		out.CheckpointId = optional(result.CheckpointID)
		if result.Context != nil {
			out.Context = spelled(result.Context.Value())
		}
		return done, nil
	}, ""
}

func (a *Adapter) deliver(ctx context.Context, body wire.ChatSessionDeliver) (*desktop.Outcome, error) {
	owner, code := a.enter(false)
	if code != "" {
		return refused(code)
	}
	defer a.leave()
	if _, err := owner.Deliver(ctx, app.DeliverCommand{CheckpointID: body.Checkpoint}); err != nil {
		return nil, err
	}
	return answer("Empty", wire.Empty{})
}

func (a *Adapter) confirm(body wire.ChatSessionConfirm) (job, string) {
	return func(ctx context.Context, owner Contexts) (wire.ChatSessionDone, error) {
		var out wire.ChatSessionConfirmed
		_, err := owner.Confirm(ctx, app.ConfirmCommand{
			ThreadID: body.Thread, TurnID: body.Turn, ModelID: body.Model, ItemID: body.Item, Signal: app.Signal(body.Signal),
		})
		if err != nil {
			code, err := classified(err)
			out.Code = &code
			return wire.ChatSessionDone{Confirmed: &out}, err
		}
		return wire.ChatSessionDone{Confirmed: &out}, nil
	}, ""
}

func (a *Adapter) restore(body wire.ChatSessionRestore) (job, string) {
	cmd := app.RestoreCommand{Loaded: body.Loaded, ModelID: body.Model}
	for _, task := range body.Tasks {
		cmd.Tasks = append(cmd.Tasks, task.Task)
	}
	return func(ctx context.Context, owner Contexts) (wire.ChatSessionDone, error) {
		result, err := owner.Restore(ctx, cmd)
		if err != nil {
			return wire.ChatSessionDone{}, err
		}
		fence := result.Fence
		out := wire.ChatSessionRestored{Status: string(fence.Status), Code: optional(fence.Code),
			Unresolved: uint32(fence.Unresolved), Held: fence.Held,
			Views: []wire.ChatSessionView{}, Swept: []wire.ChatSessionTask{}}
		for _, shown := range result.Views {
			out.Views = append(out.Views, view(shown.TaskID, shown.View))
		}
		// The list only tells; one too long for its frame is cut.
		for _, task := range result.Swept[:min(len(result.Swept), 1024)] {
			out.Swept = append(out.Swept, wire.ChatSessionTask{Task: task})
		}
		return wire.ChatSessionDone{Restored: &out}, nil
	}, ""
}

func (a *Adapter) remove(body wire.ChatSessionDelete) (job, string) {
	return func(ctx context.Context, owner Contexts) (wire.ChatSessionDone, error) {
		_, err := owner.Delete(ctx, app.DeleteCommand{TaskID: body.Task, ModelID: body.Model})
		status := "done"
		switch {
		case err != nil && failure.Of(err) == failure.Unknown:
			status = "unknown"
		case err != nil:
			status = "refused"
		}
		return wire.ChatSessionDone{Deleted: &wire.ChatSessionDeleted{Status: status}}, nil
	}, ""
}

// drain stops new compactions and says whether any call is still open.
func (a *Adapter) drain(context.Context, wire.Empty) (*desktop.Outcome, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.draining = true
	return answer("ChatSessionDrained", wire.ChatSessionDrained{Open: a.running > 0})
}
