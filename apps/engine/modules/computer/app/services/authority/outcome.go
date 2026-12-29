package authority

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func (s *Service) answer(ctx context.Context, status Status, code string) Outcome {
	var shown *document.Object
	if s.deps.Records != nil {
		shown = s.deps.Records.Current(ctx)
	}
	return Outcome{Status: status, Code: code, Document: shown}
}

func (s *Service) refused(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Refused, code)
}

func (s *Service) unknown(ctx context.Context, code string) Outcome {
	return s.answer(ctx, Unknown, code)
}
