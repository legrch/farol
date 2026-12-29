package custody

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

func (s *Service) answer(ctx context.Context, status Status, code string) Outcome {
	return Outcome{Status: status, Code: code, Document: s.deps.Records.Current(ctx)}
}

// checking claims the slot for one command of a check, one that spends its
// challenge where sends says so.
func (s *Service) checking(sends bool) (func(), bool) {
	switch {
	case s.deps.Slot == nil:
		return func() {}, true
	case sends:
		return s.deps.Slot.Send()
	}
	return s.deps.Slot.Check()
}

func (s *Service) done(ctx context.Context) Outcome { return s.answer(ctx, Done, "") }

func (s *Service) refused(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Refused, code)
}

func (s *Service) unknown(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Unknown, code)
}

// passed is the record's own answer as this command's.
func (s *Service) passed(ctx context.Context, recorded connector.Recorded) Outcome {
	return s.answer(ctx, recorded.Status, recorded.Code)
}
