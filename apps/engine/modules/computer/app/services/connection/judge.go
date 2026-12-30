package connection

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// JudgeCommand hands over what that check took of the tunnel.
type JudgeCommand struct{ Sample connector.HealthSample }

// JudgeResult is the code of what the sample found, empty for a healthy
// transport. Evidence says that the sample is about the runtime: a refusal
// without it says nothing.
type JudgeResult struct {
	Refused  string
	Evidence bool
}

// Judge reads the sample. What a failed one makes of the runtime the supervision
// finds and records itself: its check begins once this one no longer holds the
// connector, and is not waited for.
func (s *Service) Judge(ctx context.Context, command JudgeCommand) (*JudgeResult, error) {
	held, readable := s.saved(ctx)
	if !readable {
		return &JudgeResult{Refused: string(connector.RefusedAppChanged)}, nil
	}
	err := connector.JudgeHealth(held, command.Sample)
	evidence := !errors.Is(err, connector.RefusedAppChanged)
	if err != nil && evidence {
		s.failed()
	}
	return &JudgeResult{Refused: refusalOf(err), Evidence: evidence}, nil
}

// TunnelJudge is the connection's owner as the tunnel's asks it.
type TunnelJudge struct{ Owner *Service }

func (j TunnelJudge) Client(ctx context.Context, probed bool) (*capability.TunnelAdmission, error) {
	answer, err := j.Owner.Client(ctx, ClientQuery{Probed: probed})
	return (*capability.TunnelAdmission)(answer), err
}

func (j TunnelJudge) Admit(ctx context.Context, runtime string) (*capability.TunnelAdmission, error) {
	answer, err := j.Owner.Admit(ctx, AdmitQuery{Runtime: runtime})
	return (*capability.TunnelAdmission)(answer), err
}

func (j TunnelJudge) Judge(ctx context.Context, sample connector.HealthSample) (*capability.TunnelJudgement, error) {
	answer, err := j.Owner.Judge(ctx, JudgeCommand{Sample: sample})
	return (*capability.TunnelJudgement)(answer), err
}
