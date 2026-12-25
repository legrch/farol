package connection

import (
	"context"
	"errors"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// saved is the connector record as the settings now show it.
func (s *Service) saved(ctx context.Context) (connector.Settings, bool) {
	shown := s.deps.Records.Current(ctx)
	if shown == nil {
		return connector.Settings{}, false
	}
	held, err := settings.Held(shown)
	return held, err == nil
}

// refusalOf is the code of a rule's answer, empty where it admits.
func refusalOf(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// ClientQuery asks whether another tunnel client may be chosen. Probed says that
// its file was asked already: only then does a running client refuse it.
type ClientQuery struct{ Probed bool }

// ClientResult is the code that refuses it, empty where it may be chosen.
type ClientResult struct{ Refused string }

// Client judges the choice of a tunnel client. Settings that cannot be read
// refuse it.
func (s *Service) Client(ctx context.Context, query ClientQuery) (*ClientResult, error) {
	held, readable := s.saved(ctx)
	if !readable {
		return &ClientResult{Refused: codeUnavailable}, nil
	}
	return &ClientResult{Refused: refusalOf(connector.AdmitClient(held, query.Probed && s.deps.Starts.State().Running))}, nil
}

// AdmitQuery asks whether the runtime the window shows may be checked.
type AdmitQuery struct{ Runtime string }

// AdmitResult is the code that refuses the check, empty where it may be taken.
type AdmitResult struct{ Refused string }

// Admit judges a health check of the owner before anything is sampled.
func (s *Service) Admit(ctx context.Context, query AdmitQuery) (*AdmitResult, error) {
	held, readable := s.saved(ctx)
	if !readable {
		return &AdmitResult{Refused: codeUnavailable}, nil
	}
	return &AdmitResult{Refused: refusalOf(connector.AdmitHealth(held, s.deps.BuildID, query.Runtime))}, nil
}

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
