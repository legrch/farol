package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var automating = shaped[wire.ReleaseUpdateAutomatic, *releasev1.UpdatePreference]("ReleaseUpdateAutomatic", "ReleaseUpdatePreference")

// Automatic writes the choice of automatic updates. It answers what was written,
// which may be a refusal or unknown.
func (s *Server) Automatic(ctx context.Context, in *releasev1.UpdateAutomatic) (answer *releasev1.UpdatePreference, err error) {
	err = s.command(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		result, err := updater.SetAutomatic(ctx, owner.SetAutomaticCommand{Enabled: in.GetEnabled(), Scope: rules.Scope(in.GetScope())})
		if err != nil {
			return err
		}
		answer = preference(result.Preference)
		return nil
	})
	return answer, err
}
