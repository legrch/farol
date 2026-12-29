package connection

import (
	"context"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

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
