package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func (a *Adapter) acknowledge() envelope.Method {
	return command(a, "ReleaseUpdateAcknowledge", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateAcknowledge) (*envelope.Outcome, error) {
		_, err := s.Acknowledge(ctx, owner.AcknowledgeCommand{Key: body.Key})
		return completed(err)
	})
}

// automatic answers what was written, which may be a refusal or unknown.
func (a *Adapter) automatic() envelope.Method {
	return command(a, "ReleaseUpdateAutomatic", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateAutomatic) (*envelope.Outcome, error) {
		result, err := s.SetAutomatic(ctx, owner.SetAutomaticCommand{Enabled: body.Enabled, Scope: rules.Scope(value(body.Scope))})
		if err != nil {
			return failed(err)
		}
		return envelope.ShapedResult("ReleaseUpdatePreference", preference(result.Preference), nil)
	})
}

func (a *Adapter) onQuit() envelope.Method {
	return command(a, "ReleaseUpdateOnQuit", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateOnQuit) (*envelope.Outcome, error) {
		result, err := s.SetOnQuit(ctx, owner.SetOnQuitCommand{Enabled: body.Enabled})
		if err != nil {
			return failed(err)
		}
		return envelope.ShapedResult("ReleaseUpdatePreference", preference(result.Preference), nil)
	})
}
