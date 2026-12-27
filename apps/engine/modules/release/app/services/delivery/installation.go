package delivery

import (
	"context"
	"errors"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// Installation owns one invocation from outside the application. WithOwner opens
// what was selected, takes the promotion lease and calls prepare; then it claims
// the profile, once or again until the time that prepare returned, and calls run
// under every claim. It returns only once teardown of this invocation is complete.
type Installation struct {
	WithOwner func(ctx context.Context, session *updater.ClosedCommand, prepare func(context.Context, client.ClosedSite) (time.Time, error), run func(context.Context, LocalUpdate) error) error
	Now       func() time.Time
}

// Run spends the command before the first physical check. Its error is always one
// *delivery.Failure, and the session alone decides whether it is unknown: neither
// the owners nor a retained callback may publish success before the last of them
// has closed.
func (s Installation) Run(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	if !cmd.Session.BeginPreflight() {
		return nil, delivery.Refuse(delivery.SupervisorFailed)
	}
	session := *cmd.Session
	cmd.Session = &session
	defer session.AbandonLocal()
	if s.WithOwner == nil || s.Now == nil || ctx == nil || cmd.Source.Version == "" || cmd.Source.BuildID == "" || cmd.Source.Digest == "" || cmd.Path == "" || len(cmd.Manifest) == 0 || int64(len(cmd.Manifest)) > selection.SourceAsset.Ceiling() {
		return nil, delivery.Refuse(delivery.PackageRefused)
	}
	if ctx.Err() != nil {
		return nil, delivery.Refuse(delivery.PreflightExpired)
	}
	cmd.Manifest = append([]byte(nil), cmd.Manifest...)
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	start := s.Now()
	var result *ApplyResult
	var prepared, attempted, invalid, returned bool
	// A borrowed handler belongs to this stack frame, including on panic.
	defer func() { returned = true }()
	once := func(active context.Context, done *bool) bool {
		if returned || *done || invalid || active == nil || active.Err() != nil || ctx.Err() != nil {
			invalid = true
			return false
		}
		*done = true
		return true
	}
	err := s.WithOwner(ctx, &session, func(active context.Context, site client.ClosedSite) (time.Time, error) {
		if !once(active, &prepared) || site == nil {
			return time.Time{}, unknown
		}
		return s.prepare(active, cmd, site, start.Add(updater.PreflightBudget))
	}, func(active context.Context, update LocalUpdate) error {
		if !once(active, &attempted) || !session.BeginInspection() {
			return unknown
		}
		cmd.report(updater.Installing)
		got, err := update.applyInspected(active, cmd)
		if err != nil || got == nil || invalid || active.Err() != nil || ctx.Err() != nil {
			return errors.Join(unknown, err)
		}
		result = got
		return nil
	})
	if err == nil && result != nil && !invalid && ctx.Err() == nil {
		return result, nil
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) && !session.Unsettled() {
		return nil, delivery.Refuse(delivery.PreflightExpired)
	}
	return nil, settledAs(err, session.Unsettled())
}

// prepare is everything before the claim of the profile. Up to the permission of
// the Quit it only reads.
func (s Installation) prepare(ctx context.Context, cmd ApplyCommand, site client.ClosedSite, deadline time.Time) (time.Time, error) {
	var none time.Time
	if err := site.Pending(ctx); err != nil {
		return none, err
	}
	desktop, err := site.Desktop(ctx)
	if err != nil {
		return none, err
	}
	cmd.report(updater.Prepared)
	// The checks before the report took their time, and so did its reader.
	if err := site.Selected(ctx); err != nil {
		return none, err
	}
	if err := site.Pending(ctx); err != nil {
		return none, err
	}
	if !s.Now().Before(deadline) {
		return none, delivery.Refuse(delivery.PreflightExpired)
	}
	// Without a Quit nothing is about to end, so the claim is not waited for.
	var until time.Time
	if desktop != nil {
		cmd.report(updater.Quitting)
		until = s.Now().Add(updater.QuitWait)
		request := *desktop
		request.Checked = true
		closure, err := site.Quit(ctx, until, func() bool { return s.Now().Before(deadline) && cmd.Session.RequestQuit(request) })
		if err != nil {
			return none, err
		}
		if !s.Now().Before(until) || !cmd.Session.ConfirmQuit(closure) {
			return none, delivery.Uncertain(delivery.QuitUnconfirmed)
		}
	}
	if !cmd.Session.ClaimIfVacant() {
		return none, delivery.Refuse(delivery.SupervisorFailed)
	}
	return until, nil
}

func (c ApplyCommand) report(stage updater.Stage) {
	if c.Report != nil {
		c.Report(stage)
	}
}

// settledAs is the one failure that a caller hears. A code that says only that a
// preparation or a recovery stopped gives way to the reason beneath it.
func settledAs(err error, unsettled bool) *delivery.Failure {
	code := delivery.SupervisorFailed
	if unsettled {
		code = settled.PreparationUnknown
	}
	updater.Walk(err, func(e error) bool {
		failure, ok := e.(*delivery.Failure)
		if !ok || failure == nil || failure.Code == settled.PreparationUnknown || failure.Code == settled.Unavailable {
			return true
		}
		code = failure.Code
		return false
	})
	return &delivery.Failure{Code: code, Unknown: unsettled}
}
