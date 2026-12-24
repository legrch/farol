package update

import (
	"context"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/update"
	rules "github.com/legrch/farol/apps/engine/modules/release/domain/update"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

func (a *Adapter) check() envelope.Method {
	return command(a, "ReleaseUpdateCheck", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateCheck) (*envelope.Outcome, error) {
		_, err := s.Check(ctx, owner.CheckCommand{Manual: body.Manual})
		return completed(err)
	})
}

func (a *Adapter) manual() envelope.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*envelope.Outcome, error) {
		_, err := s.ManualCheck(ctx, owner.ManualCheckCommand{})
		return completed(err)
	})
}

func (a *Adapter) scheduled() envelope.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*envelope.Outcome, error) {
		_, err := s.ScheduledCheck(ctx, owner.ScheduledCheckCommand{})
		return completed(err)
	})
}

func (a *Adapter) download() envelope.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*envelope.Outcome, error) {
		_, err := s.Download(ctx, owner.DownloadCommand{})
		return completed(err)
	})
}

func (a *Adapter) skip() envelope.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*envelope.Outcome, error) {
		_, err := s.Skip(ctx, owner.SkipCommand{})
		return completed(err)
	})
}

func (a *Adapter) later() envelope.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*envelope.Outcome, error) {
		_, err := s.Later(ctx, owner.LaterCommand{})
		return completed(err)
	})
}

// prepare replaces the admitted package only when the request names its build.
func (a *Adapter) prepare() envelope.Method {
	return command(a, "ReleaseUpdatePrepare", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdatePrepare) (*envelope.Outcome, error) {
		_, err := s.PrepareLocal(ctx, owner.PrepareLocalCommand{
			Replacing: body.ExpectedBuildId != nil, BuildID: value(body.ExpectedBuildId),
		})
		return completed(err)
	})
}

func (a *Adapter) restart() envelope.Method {
	return command(a, "ReleaseUpdateCommand", func(ctx context.Context, s *owner.Service, _ wire.ReleaseUpdateCommand) (*envelope.Outcome, error) {
		_, err := s.Restart(ctx, owner.RestartCommand{})
		return completed(err)
	})
}

func (a *Adapter) confirm() envelope.Method {
	return command(a, "ReleaseUpdateConfirm", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateConfirm) (*envelope.Outcome, error) {
		_, err := s.ConfirmRestart(ctx, owner.ConfirmRestartCommand{Version: body.Version})
		return completed(err)
	})
}

func (a *Adapter) restore() envelope.Method {
	return command(a, "ReleaseUpdateRestore", func(ctx context.Context, s *owner.Service, body wire.ReleaseUpdateRestore) (*envelope.Outcome, error) {
		_, err := s.Restore(ctx, owner.RestoreCommand{Action: rules.Action(body.Action)})
		return completed(err)
	})
}
