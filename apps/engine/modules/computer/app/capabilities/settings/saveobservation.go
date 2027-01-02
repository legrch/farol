package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/sighting"
)

// SaveObservation orders a retained result against the saved page evidence
// inside the same writer turn that publishes it.
func (s *Capability) SaveObservation(ctx context.Context, state, code, partition string, updated time.Time) error {
	if s == nil {
		return failure.New(failure.Refused, codeUnavailable)
	}
	change := request.Change{
		Rule:          sighting.RecoverObservation(state, code, partition, s.deps.BuildID, stamp(updated)),
		SkipUnchanged: true,
	}
	answer := s.Change(ctx, change)
	switch answer.Status {
	case Done:
		return nil
	case Refused:
		code := answer.Code
		switch code {
		case codeWriteFailed:
			code = "SETTINGS_NOT_SAVED"
		case codeInvalid, codeAuthority, codeIncomplete, codeUncertain:
		default:
			code = codeUnavailable
		}
		return failure.New(failure.Refused, code)
	default:
		return failure.New(failure.Unknown, codeWriteFailed)
	}
}
