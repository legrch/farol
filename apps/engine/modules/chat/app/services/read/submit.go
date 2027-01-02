package read

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// SubmitPreviewCommand asks for the one Send of the held preview under the facts of
// now. Saved: the saved conversation is still the one the preview was made
// beside. Confirmed: the owner was shown that the account is approved. Policy,
// Profiles and Request select the model. Digest covers all three.
type SubmitPreviewCommand struct {
	OperationID string
	ID          string
	Facts       task.Facts
	Saved       bool
	Confirmed   bool
	Policy      selection.TaskPolicy
	Profiles    []selection.BrowserProfile
	Request     selection.ModelRequest
	Digest      [32]byte
}

// SubmitPreviewResult has the queued turn where Started: it was sent, found no free page
// and stays queued, or has ended, as its state says. Otherwise Code says why
// nothing was queued, and Dropped that the preview is gone.
type SubmitPreviewResult struct {
	Code    string
	Dropped bool
	Started *Started
}

// SubmitPreview judges the preview, takes the model, turns the intent into a turn and
// sends it. Up to the turn a refusal leaves nothing queued and the preview as it
// is. From there on the preview is given to its Send: a failure is unknown and
// nothing is asked again.
func (s submission) SubmitPreview(ctx context.Context, cmd SubmitPreviewCommand) (*SubmitPreviewResult, error) {
	held, err := s.parts.Previews.FindAndHold()
	if err != nil {
		return nil, err
	}
	defer func() { s.parts.Previews.Release(held) }()
	if held == nil || held.ID != cmd.ID {
		return &SubmitPreviewResult{Code: domain.ErrPreviewAbsent.Code()}, nil
	}
	if held.Given {
		// Its message may have been sent, so this is no refusal of it.
		return nil, domain.ErrConversationUnconfirmed
	}
	if held.Kept {
		// It was given up, by the owner or because it was over, and only the
		// taking back of its intent failed.
		return nil, domain.ErrReadReview
	}
	currentResult, err := s.parts.Tasks.Current(ctx, capabilityport.CurrentParams{
		Kind:      operation.Readonly,
		Workspace: "",
		ID:        cmd.ID,
		Shown:     cmd.ID,
		Facts:     cmd.Facts,
	})
	if err != nil {
		return nil, err
	}
	verdict := currentResult.Verdict
	approved := held.Approval != nil && held.Approval.Err == nil && cmd.Confirmed
	next := read.BeforeQueue(verdict, cmd.Saved, approved)
	if next.Code != "" {
		if next.Drop {
			if err := s.discard(ctx, held); err != nil {
				return nil, err
			}
			held = nil
		}
		return &SubmitPreviewResult{
			Code:    next.Code,
			Dropped: next.Drop,
		}, nil
	}
	began := s.parts.Clock.NowMillis()
	started, why := s.start(ctx, cmd, held)
	if why != nil && why.Kind() == failure.Refused {
		return &SubmitPreviewResult{Code: why.Code()}, nil
	}
	held.Given = true
	if why != nil {
		return nil, why
	}
	result := &SubmitPreviewResult{Started: started}
	if s.parts.Clock.NowMillis()-began > uint64(budget.Milliseconds()) {
		return result, nil
	}
	_, err = s.parts.Sender.Send(ctx, started.Turn.HandleID)
	// The message was not sent and its turn has ended, which the next question
	// about the turn answers.
	if err != nil && !errors.Is(err, clientport.ErrNotHandedOut) {
		return nil, failure.Wrap(failure.Unknown, domain.ErrConversationUnconfirmed.Code(), err)
	}
	return result, nil
}

// Started is the turn a Send made and the model it was made for.
type Started struct {
	Turn    read.Turn
	Capture selection.Capture
}

// Submitter sends one preview with the caller's wire check.
type Submitter interface {
	SubmitPreview(context.Context, SubmitPreviewCommand) (*SubmitPreviewResult, error)
}

type submission struct {
	*Service
	valid func(selection.Capture) bool
}

// Submissions exposes the preview operations with a separate check for each send.
type Submissions struct {
	*Service
}

// For binds the answer check to one submission.
func (p Submissions) For(valid func(selection.Capture) bool) Submitter {
	return submission{p.Service, valid}
}

// start captures the model and turns the intent into its queued turn.
func (s submission) start(ctx context.Context, cmd SubmitPreviewCommand, held *capabilityport.Preview) (*Started, *failure.Error) {
	resolving, err := s.parts.IDs.NewID()
	if err != nil {
		return nil, domain.ErrConversationRefused
	}
	capture, err := s.parts.Intents.Resolve(ctx, peerport.ResolveParams{
		Operation: resolving,
		Receipt:   held.Receipt,
		Digest:    cmd.Digest,
	}, func(account string) (selection.Capture, error) {
		return s.choose(cmd, account)
	})
	if err != nil {
		return nil, read.StartFailure(err, false)
	}
	promoteResult, err := s.parts.Intents.Promote(ctx, peerport.PromoteParams{
		Operation: cmd.OperationID,
		Receipt:   held.Receipt,
		Capture:   capture,
		Prompt:    held.Prompt,
	})
	busy := promoteResult != nil && promoteResult.Busy
	if err != nil || busy {
		return nil, read.StartFailure(err, busy)
	}
	return &Started{
		Turn:    promoteResult.Turn,
		Capture: capture,
	}, nil
}

func (s submission) choose(cmd SubmitPreviewCommand, account string) (selection.Capture, error) {
	chosen, err := s.parts.Models.Resolve(capabilityport.ResolveParams{
		Policy:    cmd.Policy,
		Requested: cmd.Request,
		Profiles:  cmd.Profiles,
		AccountID: account,
	})
	if err != nil {
		return selection.Capture{}, err
	}
	capture := *chosen
	if !s.valid(capture) {
		return selection.Capture{}, domain.ErrConversationRefused
	}
	return capture, nil
}

// budget is how long a promotion may take for its turn to be sent by the same
// command: with both page steps the answer still arrives in time. A turn that
// is queued later than that is sent by the next question about it.
const budget = 4 * time.Second
