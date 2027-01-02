package connection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Judge reads the sample. What a failed one makes of the runtime the supervision
// finds and records itself: its check begins once this one no longer holds the
// connector, and is not waited for.
func (s *Capability) Judge(ctx context.Context, sample connector.HealthSample) (*capabilityport.TunnelJudgement, error) {
	held, readable := s.saved(ctx)
	if !readable {
		return &capabilityport.TunnelJudgement{Refused: string(domain.ErrConnectorAppChanged)}, nil
	}
	err := connector.JudgeHealth(held, sample)
	evidence := !errors.Is(err, domain.ErrConnectorAppChanged)
	if err != nil && evidence {
		s.failed()
	}
	return &capabilityport.TunnelJudgement{
		Refused:  refusalOf(err),
		Evidence: evidence,
	}, nil
}
