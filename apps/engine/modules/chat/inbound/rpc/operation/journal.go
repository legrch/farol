package operation

import (
	"context"
	"time"

	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	chattask "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	preparedtask "github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// ConnectRead gives the read owner its preparation and turn commands.
func ConnectRead(parts *chatread.Dependencies, prepared *chattask.Service, sender *turnsvc.Service) {
	parts.Tasks = readTasks{Prepared: prepared}
	parts.Sender = turnSender{Sender: sender}
}

// readTasks is the owner of the prepared task as the read-only operation uses it.
type readTasks struct{ Prepared *chattask.Service }

func (t readTasks) Prepare(ctx context.Context, id, shown, workspace string, facts preparedtask.Facts) (time.Time, error) {
	got, err := t.Prepared.Prepare(ctx, chattask.PrepareCommand{ID: id, Shown: shown, Kind: operation.Readonly, Workspace: workspace, Facts: facts})
	if err != nil {
		return time.Time{}, err
	}
	return got.Until, nil
}

func (t readTasks) Judge(ctx context.Context, id string, facts preparedtask.Facts) (preparedtask.Verdict, error) {
	got, err := t.Prepared.Current(ctx, chattask.CurrentQuery{Kind: operation.Readonly, ID: id, Shown: id, Facts: facts})
	if err != nil {
		return preparedtask.Verdict{}, err
	}
	return got.Verdict, nil
}

func (t readTasks) Forget(ctx context.Context, id string) error {
	_, err := t.Prepared.Cancel(ctx, chattask.CancelCommand{ID: id, KeepRecord: true})
	return err
}

// turnSender is the one sender of queued turns as an operation asks it.
type turnSender struct{ Sender *turnsvc.Service }

func (s turnSender) Send(ctx context.Context, handle string) error {
	_, err := s.Sender.Send(ctx, turnsvc.SendCommand{Handle: handle})
	return err
}
