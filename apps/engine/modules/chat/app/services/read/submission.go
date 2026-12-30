package read

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	rules "github.com/legrch/farol/apps/engine/modules/chat/domain/read"
	domainselection "github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

// SubmitCommand asks for the one Send of the held preview under the facts of
// now. Saved: the saved conversation is still the one the preview was made
// beside. Confirmed: the owner was shown that the account is approved. Policy,
// Profiles and Request select the model. Digest covers all three.
type SubmitCommand struct {
	OperationID, ID string
	Facts           task.Facts
	Saved           bool
	Confirmed       bool
	Policy          domainselection.TaskPolicy
	Profiles        []domainselection.BrowserProfile
	Request         domainselection.ModelRequest
	Digest          [32]byte
}

// SubmitResult has the queued turn where Started: it was sent, found no free page
// and stays queued, or has ended, as its state says. Otherwise Code says why
// nothing was queued, and Dropped that the preview is gone.
type SubmitResult struct {
	Code    string
	Dropped bool
	Started *Started
}

// Started is the turn a Send made and the model it was made for.
type Started struct {
	Turn    rules.Turn
	Capture domainselection.Capture
}

// Submitter sends one preview with the caller's wire check.
type Submitter interface {
	Submit(context.Context, SubmitCommand) (*SubmitResult, error)
}

type submission struct {
	*Service
	valid func(domainselection.Capture) bool
}

// Submissions exposes the preview operations with a separate check for each send.
type Submissions struct{ *Service }

// For binds the answer check to one submission.
func (p Submissions) For(valid func(domainselection.Capture) bool) Submitter {
	return submission{p.Service, valid}
}

// Submit judges the preview, takes the model, turns the intent into a turn and
// sends it. Up to the turn a refusal leaves nothing queued and the preview as it
// is. From there on the preview is given to its Send: a failure is unknown and
// nothing is asked again.
func (s submission) Submit(ctx context.Context, cmd SubmitCommand) (*SubmitResult, error) {
	held, err := s.take()
	if err != nil {
		return nil, err
	}
	defer func() { s.release(held) }()
	if held == nil || held.id != cmd.ID {
		return refused(rules.ErrAbsent, false), nil
	}
	if held.given {
		// Its message may have been sent, so this is no refusal of it.
		return nil, rules.ErrUnconfirmed
	}
	if held.kept {
		// It was given up, by the owner or because it was over, and only the
		// taking back of its intent failed.
		return nil, rules.ErrReview
	}
	over, drop, err := s.judge(ctx, cmd)
	if err != nil {
		return nil, err
	}
	if over != nil {
		if !drop {
			return refused(over, false), nil
		}
		if err := s.discard(ctx, held); err != nil {
			return nil, err
		}
		held = nil
		return refused(over, true), nil
	}
	if held.approval == nil || held.approval.err != nil || !cmd.Confirmed {
		return refused(rules.ErrAccount, false), nil
	}
	began := s.parts.Clock.NowMillis()
	started, err := s.start(ctx, cmd, held)
	var own *failure.Error
	if errors.As(err, &own) && own.Kind() == failure.Refused {
		return refused(own, false), nil
	}
	if err != nil {
		return nil, err
	}
	result := &SubmitResult{Started: started}
	if s.parts.Clock.NowMillis()-began > uint64(budget.Milliseconds()) {
		return result, nil
	}
	err = s.parts.Sender.Send(ctx, started.Turn.HandleID)
	// The message was not sent and its turn has ended, which the next question
	// about the turn answers.
	if err != nil && !errors.Is(err, client.ErrNotHandedOut) {
		return nil, failure.Wrap(failure.Unknown, rules.ErrUnconfirmed.Code(), err)
	}
	return result, nil
}

func refused(why *failure.Error, dropped bool) *SubmitResult {
	return &SubmitResult{Code: why.Code(), Dropped: dropped}
}

// judge is why the preview may not be sent now, and whether it is over.
func (s *Service) judge(ctx context.Context, cmd SubmitCommand) (over *failure.Error, drop bool, err error) {
	verdict, err := s.parts.Tasks.Judge(ctx, cmd.ID, cmd.Facts)
	if err != nil {
		return nil, false, err
	}
	if code := verdict.Code; code != "" {
		return failure.New(failure.Refused, code), verdict.Drop, nil
	}
	if !cmd.Saved {
		return rules.ErrExpired, true, nil
	}
	return nil, false, nil
}

// start captures the model and turns the intent into its queued turn.
func (s submission) start(ctx context.Context, cmd SubmitCommand, held *preview) (*Started, error) {
	resolving, err := s.parts.NewID()
	if err != nil {
		return nil, rules.ErrRefused
	}
	capture, err := s.parts.Intents.Resolve(ctx, resolving, held.receipt, cmd.Digest, func(account string) (domainselection.Capture, error) {
		return s.choose(cmd, account)
	})
	if err != nil {
		// Nothing was promoted, so the preview may still be discarded.
		if failure.Of(err) == failure.Refused {
			return nil, rules.ErrRefused
		}
		held.given = true
		return nil, unconfirmed(err)
	}
	turn, busy, err := s.parts.Intents.Promote(ctx, cmd.OperationID, held.receipt, capture, held.prompt)
	if busy {
		return nil, rules.ErrConversationBusy
	}
	// A clean refusal captured nothing either: the preview stands.
	if err != nil && failure.Of(err) == failure.Refused {
		return nil, rules.ErrRefused
	}
	held.given = true
	if err != nil {
		return nil, unconfirmed(err)
	}
	return &Started{Turn: turn, Capture: capture}, nil
}

func (s submission) choose(cmd SubmitCommand, account string) (domainselection.Capture, error) {
	chosen, err := s.parts.Models.Resolve(cmd.Policy, cmd.Request, cmd.Profiles, account)
	if err != nil {
		return domainselection.Capture{}, err
	}
	capture := *chosen
	if !s.valid(capture) {
		return domainselection.Capture{}, rules.ErrRefused
	}
	return capture, nil
}

func unconfirmed(cause error) error {
	return failure.Wrap(failure.Unknown, rules.ErrUnconfirmed.Code(), cause)
}
