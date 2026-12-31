package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

type SaveObservationCommand struct {
	State, Code, Partition string
	Updated                time.Time
}

type SaveObservationResult struct{}

// SaveObservation orders a retained result against the saved page evidence
// inside the same writer turn that publishes it.
func (s *Service) SaveObservation(ctx context.Context, cmd SaveObservationCommand) (*SaveObservationResult, error) {
	if s == nil {
		return nil, failure.New(failure.Refused, codeUnavailable)
	}
	change := request.Change{
		Rule: settings.RecoverObservation(cmd.State, cmd.Code, cmd.Partition, s.deps.BuildID, stamp(cmd.Updated)), SkipUnchanged: true,
	}
	answer, err := s.Change(ctx, ChangeCommand(change))
	if err != nil {
		return nil, err
	}
	switch answer.Status {
	case Done:
		return &SaveObservationResult{}, nil
	case Refused:
		code := answer.Code
		switch code {
		case codeWriteFailed:
			code = "SETTINGS_NOT_SAVED"
		case codeInvalid, codeAuthority, codeIncomplete, codeUncertain:
		default:
			code = codeUnavailable
		}
		return nil, failure.New(failure.Refused, code)
	default:
		return nil, failure.New(failure.Unknown, codeWriteFailed)
	}
}
