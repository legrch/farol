package read

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// PreparePreviewCommand previews one picked file. OperationID is the admission's own
// and ID that of the task. Shown is the preview the desktop still shows, and
// Facts are those the preparation was begun with.
type PreparePreviewCommand struct {
	OperationID string
	ID          string
	Shown       string
	SessionID   string
	TurnID      string
	Workspace   string
	Label       string
	Path        string
	Publication read.Publication
	Digest      string
	Facts       task.Facts
}

// PreparePreviewResult is what the preview shows of the file and of its time.
type PreparePreviewResult struct {
	Until      time.Time
	Bytes      uint64
	Characters int
}

// PreparePreview admits the intent, reads the file under it, writes the prompt and
// holds the preview. Whatever stops it after the admission takes the intent back
// first, and is then a refusal; an intent that was not taken back is unknown.
//
// A held preview that the desktop does not show, because the answer that made it
// was lost, can be discarded by nobody. It is taken back first, and nothing is
// admitted before that is known.
func (s *Service) PreparePreview(ctx context.Context, cmd PreparePreviewCommand) (*PreparePreviewResult, error) {
	held, err := s.parts.Previews.FindAndHold()
	if err != nil {
		return nil, err
	}
	defer func() { s.parts.Previews.Release(held) }()
	if held != nil && !held.Given {
		if held.ID == cmd.Shown {
			return nil, domain.ErrPreviewPending
		}
		if err := s.discard(ctx, held); err != nil {
			return nil, err
		}
		held = nil
	}
	receipt, err := s.parts.Intents.Admit(ctx, peerport.ReadAdmission{
		OperationID: cmd.OperationID,
		Publication: cmd.Publication,
		SessionID:   cmd.SessionID,
		TaskID:      cmd.ID,
		TurnID:      cmd.TurnID,
		Workspace:   cmd.Workspace,
		Digest:      cmd.Digest,
	})
	if err != nil {
		if failure.Of(err) == failure.Refused {
			return nil, domain.ErrNotAdmitted
		}
		return nil, domain.ErrReadReview
	}
	next := &capabilityport.Preview{
		ID:      cmd.ID,
		Receipt: receipt,
	}
	result, err := s.fill(ctx, cmd, next)
	if err != nil {
		if kept := s.withdraw(ctx, next); kept != nil {
			// The preview stays, so that nothing is admitted beside its intent.
			held = next
			return nil, kept
		}
		return nil, takenBack(err)
	}
	held = next
	return result, nil
}

const (
	// unreadable is the code of a file that was not read for no named reason.
	unreadable = "WORKSPACE_READ_FAILED"
	// unheld is that of a task that was not held for none.
	unheld = "CHATGPT_TASK_JOURNAL_FAILED"
)

// fill reads the file, writes the prompt and has the task held.
func (s *Service) fill(ctx context.Context, cmd PreparePreviewCommand, next *capabilityport.Preview) (*PreparePreviewResult, error) {
	file, err := s.parts.Intents.Read(ctx, peerport.ReadParams{
		Receipt:   next.Receipt,
		Workspace: cmd.Workspace,
		Path:      cmd.Path,
	})
	if err != nil {
		return nil, failure.New(failure.Refused, reason(err, unreadable))
	}
	prompt, err := read.Compose(cmd.Label, cmd.Path, file.Text)
	if err != nil {
		return nil, err
	}
	next.Prompt = prompt.Text
	prepareResult, err := s.parts.Tasks.Prepare(ctx, capabilityport.PrepareTaskParams{
		ID:        cmd.ID,
		Shown:     cmd.Shown,
		Kind:      operation.Readonly,
		Workspace: cmd.Workspace,
		Facts:     cmd.Facts,
		Paths:     nil,
	})
	if err != nil {
		return nil, err
	}
	until := prepareResult.Until
	return &PreparePreviewResult{
		Until:      until,
		Bytes:      file.Bytes,
		Characters: prompt.Characters,
	}, nil
}

// takenBack is the refusal of a preview whose intent was withdrawn: nothing of it
// is left, whatever its cause may have written of an older task. The cause is not
// wrapped, because an unknown one would make the refusal unknown.
func takenBack(cause error) error {
	return failure.New(failure.Refused, reason(cause, unheld))
}

// reason is the code of a failure, or the given one where it has none.
func reason(err error, unnamed string) string {
	var own *failure.Error
	if errors.As(err, &own) {
		return own.Code()
	}
	return unnamed
}
