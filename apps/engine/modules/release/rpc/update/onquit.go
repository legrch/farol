package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
)

var consenting = shaped[wire.ReleaseUpdateOnQuit, *releasev1.UpdatePreference]("ReleaseUpdateOnQuit", "ReleaseUpdatePreference")

// OnQuit writes the choice of an installation at a normal Quit, and answers as
// Automatic does.
func (s *Server) OnQuit(ctx context.Context, in *releasev1.UpdateOnQuit) (answer *releasev1.UpdatePreference, err error) {
	err = s.command(ctx, in.GetDeadlineMillis(), func(ctx context.Context, updater *owner.Service) error {
		result, err := updater.SetOnQuit(ctx, owner.SetOnQuitCommand{Enabled: in.GetEnabled()})
		if err != nil {
			return err
		}
		answer = preference(result.Preference)
		return nil
	})
	return answer, err
}
