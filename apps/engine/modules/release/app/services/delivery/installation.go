package delivery

import (
	"context"
	"errors"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
)

// Installation owns one local invocation. WithOwner lends the physical owners
// synchronously and returns only once teardown of this invocation is complete.
// A live Engine request has already spent its route and cannot enter here.
type Installation struct {
	WithOwner func(ctx context.Context, source release.Build, path string, manifest []byte, run func(context.Context, LocalUpdate) error) error
}

// Run consumes the route before the first physical check. Neither the handler
// nor a retained callback may publish success before the last owner closes.
func (s Installation) Run(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	if !cmd.Session.BeginInspection() {
		return nil, unknown
	}
	session := *cmd.Session
	cmd.Session = &session
	defer session.AbandonLocal()
	if s.WithOwner == nil || ctx == nil || ctx.Err() != nil || cmd.Source.Version == "" || cmd.Source.BuildID == "" || cmd.Source.Digest == "" || cmd.Path == "" || len(cmd.Manifest) == 0 || int64(len(cmd.Manifest)) > selection.SourceAsset.Ceiling() {
		return nil, delivery.Refuse(delivery.PackageRefused)
	}
	cmd.Manifest = append([]byte(nil), cmd.Manifest...)
	var result *ApplyResult
	var attempted, invalid, returned bool
	// A borrowed handler belongs to this stack frame, including on panic.
	defer func() { returned = true }()
	err := s.WithOwner(ctx, cmd.Source, cmd.Path, append([]byte(nil), cmd.Manifest...), func(active context.Context, update LocalUpdate) error {
		if returned || attempted || invalid || active == nil || active.Err() != nil || ctx.Err() != nil {
			invalid = true
			return unknown
		}
		attempted = true
		got, err := update.applyInspected(active, cmd)
		if err != nil || got == nil || invalid || active.Err() != nil || ctx.Err() != nil {
			return errors.Join(unknown, err)
		}
		result = got
		return nil
	})
	if err != nil && !attempted && !invalid {
		return nil, err
	}
	if err != nil || result == nil || invalid || ctx.Err() != nil {
		return nil, errors.Join(unknown, err, ctx.Err())
	}
	return result, nil
}
