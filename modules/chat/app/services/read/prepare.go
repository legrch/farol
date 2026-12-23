package read

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/modules/chat/app/ports/peer"
	rules "github.com/legrch/farol/modules/chat/domain/read"
	"github.com/legrch/farol/modules/chat/domain/task"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
)

// unreadable is the code of a file that was not read for no named reason.
const unreadable = "WORKSPACE_READ_FAILED"

// PrepareCommand previews one picked file. OperationID is the admission's own
// and ID that of the task. Shown is the preview the desktop still shows, and
// Facts are those the preparation was begun with.
type PrepareCommand struct {
	OperationID, ID, Shown string
	SessionID, TurnID      string
	Workspace, Label, Path string
	Publication            peer.ReadPublication
	Digest                 string
	Facts                  task.Facts
}

// PrepareResult is what the preview shows of the file and of its time.
type PrepareResult struct {
	Until      time.Time
	Bytes      uint64
	Characters int
}

// Prepare admits the intent, reads the file under it, writes the prompt and
// holds the preview. Whatever stops it after the admission takes the intent back
// first, and is then a refusal; an intent that was not taken back is unknown.
func (s *Service) Prepare(ctx context.Context, cmd PrepareCommand) (*PrepareResult, error) {
	held, err := s.take()
	if err != nil {
		return nil, err
	}
	defer func() { s.release(held) }()
	if held != nil && !held.given {
		return nil, rules.ErrPending
	}
	receipt, err := s.parts.Intents.Admit(ctx, peer.ReadAdmission{OperationID: cmd.OperationID, Publication: cmd.Publication,
		SessionID: cmd.SessionID, TaskID: cmd.ID, TurnID: cmd.TurnID, Workspace: cmd.Workspace, Digest: cmd.Digest})
	if err != nil {
		if failure.Of(err) == failure.Refused {
			return nil, rules.ErrNotAdmitted
		}
		return nil, rules.ErrReview
	}
	next := &preview{id: cmd.ID, receipt: receipt}
	result, err := s.fill(ctx, cmd, next)
	if err != nil {
		if kept := s.withdraw(ctx, next); kept != nil {
			// The preview stays, so that nothing is admitted beside its intent.
			held = next
			return nil, kept
		}
		return nil, err
	}
	held = next
	return result, nil
}

// fill reads the file, writes the prompt and has the task held.
func (s *Service) fill(ctx context.Context, cmd PrepareCommand, next *preview) (*PrepareResult, error) {
	file, err := s.parts.Intents.Read(ctx, next.receipt, cmd.Workspace, cmd.Path)
	if err != nil {
		return nil, unread(err)
	}
	prompt, err := rules.Compose(cmd.Label, cmd.Path, file.Text)
	if err != nil {
		return nil, err
	}
	next.prompt = prompt.Text
	until, err := s.parts.Tasks.Prepare(ctx, cmd.ID, cmd.Shown, cmd.Workspace, cmd.Facts)
	if err != nil {
		return nil, err
	}
	return &PrepareResult{Until: until, Bytes: file.Bytes, Characters: prompt.Characters}, nil
}

// unread is the refusal of a file that was not read: reading changes nothing.
func unread(err error) error {
	code := unreadable
	var own *failure.Error
	if errors.As(err, &own) {
		code = own.Code()
	}
	return failure.Wrap(failure.Refused, code, err)
}
