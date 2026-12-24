package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func (a *Adapter) acknowledge() desktop.Method {
	return command(a, "ReleaseUpdateAcknowledge", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateAcknowledge) (*desktop.Outcome, error) {
		_, err := s.Acknowledge(ctx, owner.AcknowledgeCommand{Key: body.Key})
		return completed(err)
	})
}

// automatic answers what was written, which may be a refusal or unknown.
func (a *Adapter) automatic() desktop.Method {
	return command(a, "ReleaseUpdateAutomatic", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateAutomatic) (*desktop.Outcome, error) {
		result, err := s.SetAutomatic(ctx, owner.SetAutomaticCommand{Enabled: body.Enabled, Scope: rules.Scope(value(body.Scope))})
		if err != nil {
			return failed(err)
		}
		return desktop.ShapedResult("ReleaseUpdatePreference", preference(result.Preference), nil)
	})
}

func (a *Adapter) onQuit() desktop.Method {
	return command(a, "ReleaseUpdateOnQuit", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateOnQuit) (*desktop.Outcome, error) {
		result, err := s.SetOnQuit(ctx, owner.SetOnQuitCommand{Enabled: body.Enabled})
		if err != nil {
			return failed(err)
		}
		return desktop.ShapedResult("ReleaseUpdatePreference", preference(result.Preference), nil)
	})
}
