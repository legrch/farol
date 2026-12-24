package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

func (a *Adapter) check() desktop.Method {
	return command(a, "ReleaseUpdateCheck", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateCheck) (*desktop.Outcome, error) {
		_, err := s.Check(ctx, owner.CheckCommand{Manual: body.Manual})
		return completed(err)
	})
}

func (a *Adapter) manual() desktop.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*desktop.Outcome, error) {
		_, err := s.ManualCheck(ctx, owner.ManualCheckCommand{})
		return completed(err)
	})
}

func (a *Adapter) scheduled() desktop.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*desktop.Outcome, error) {
		_, err := s.ScheduledCheck(ctx, owner.ScheduledCheckCommand{})
		return completed(err)
	})
}

func (a *Adapter) download() desktop.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*desktop.Outcome, error) {
		_, err := s.Download(ctx, owner.DownloadCommand{})
		return completed(err)
	})
}

func (a *Adapter) skip() desktop.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*desktop.Outcome, error) {
		_, err := s.Skip(ctx, owner.SkipCommand{})
		return completed(err)
	})
}

func (a *Adapter) later() desktop.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*desktop.Outcome, error) {
		_, err := s.Later(ctx, owner.LaterCommand{})
		return completed(err)
	})
}

// prepare replaces the admitted package only when the request names its build.
func (a *Adapter) prepare() desktop.Method {
	return command(a, "ReleaseUpdatePrepare", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdatePrepare) (*desktop.Outcome, error) {
		_, err := s.PrepareLocal(ctx, owner.PrepareLocalCommand{
			Replacing: body.ExpectedBuildId != nil, BuildID: value(body.ExpectedBuildId),
		})
		return completed(err)
	})
}

func (a *Adapter) restart() desktop.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*desktop.Outcome, error) {
		_, err := s.Restart(ctx, owner.RestartCommand{})
		return completed(err)
	})
}

func (a *Adapter) confirm() desktop.Method {
	return command(a, "ReleaseUpdateConfirm", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateConfirm) (*desktop.Outcome, error) {
		_, err := s.ConfirmRestart(ctx, owner.ConfirmRestartCommand{Version: body.Version})
		return completed(err)
	})
}

func (a *Adapter) restore() desktop.Method {
	return command(a, "ReleaseUpdateRestore", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateRestore) (*desktop.Outcome, error) {
		_, err := s.Restore(ctx, owner.RestoreCommand{Action: rules.Action(body.Action)})
		return completed(err)
	})
}
