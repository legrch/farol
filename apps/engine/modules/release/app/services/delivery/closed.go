package delivery

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// Offline is borrowed for one explicit command by the profile lifetime
// owner. Work checks the same profile's remaining obligations and gives
// the expiry of its saved task route. Only a confirmed absence gives nil
// without error. A quit receipt alone does not establish quiescence.
type Offline struct {
	Service *Service
	Owner   client.OfflineOwner
	Backup  client.OfflinePreservation
	Work    func(ctx context.Context, root string) (expiresMS *int64, err error)
}

// Settle runs the original startup recovery only after excluding surviving
// writers and helpers. The caller supplies the previously accepted source,
// never a build inferred from the executing helper or an arbitrary path.
func (o Offline) Settle(ctx context.Context, cmd SettleCommand, session *updater.ClosedCommand) (*SettleResult, error) {
	unknown := delivery.Uncertain(settled.Unavailable)
	if !session.BeginInspection() {
		return nil, unknown
	}
	return o.settleInspected(ctx, cmd, session, nil)
}

// settleInspected is shared with the one-shot owner that spent its route
// before it made the first physical observation of the installed source.
func (o Offline) settleInspected(ctx context.Context, cmd SettleCommand, session *updater.ClosedCommand, vacant func() bool) (*SettleResult, error) {
	unknown := delivery.Uncertain(settled.Unavailable)
	admitted := false
	defer func() {
		if !admitted {
			session.AbandonLocal()
		}
	}()
	s := o.Service
	if ctx == nil || ctx.Err() != nil || s == nil || s.owner != nil && s.spanned != cmd.Root || s.cleanup != nil || s.opened != nil || o.Owner == nil || o.Work == nil || o.Backup == nil ||
		cmd.Root == "" || cmd.Slot == "" || cmd.Source == nil || cmd.Source.Image.Slot != cmd.Slot || cmd.Source.Digest == "" ||
		cmd.Running.Version == "" || cmd.Running.BuildID == "" || cmd.Running.BuildVersion == "" {
		return nil, unknown
	}
	// The measurement below is extra corroboration of an accepted baseline.
	source := *cmd.Source
	cmd.Source = &source
	build := release.Build{Version: cmd.Running.Version, BuildID: cmd.Running.BuildID, Digest: source.Digest}
	owners := func() (updater.ClosedOwnership, bool) {
		held, err := o.Owner.OfflineOwnership(ctx, cmd.Root, cmd.Slot)
		return held, err == nil && ctx.Err() == nil && held.Engine == updater.EngineAbsent && held.ProfileHeld && held.PromotionHeld && held.SlotHeld
	}
	if _, ok := owners(); !ok {
		return nil, unknown
	}
	leave, err := s.enter(ctx, cmd.Root)
	if err != nil {
		return nil, err
	}
	defer leave()
	current := func() bool { return ctx.Err() == nil && s.owner.Current(s.priorRoot()) }
	var routeBound, routePresent bool
	var routeExpiry int64
	observe := func() (updater.Closure, error) {
		if !current() {
			return updater.Closure{}, unknown
		}
		if ok, err := s.Slot.Holds(ctx, cmd.Slot, build); err != nil || !ok {
			return updater.Closure{}, delivery.Uncertain(settled.SourceUnconfirmed)
		}
		// Slot measurement can be slow. Read pending work afterwards so it
		// cannot start during the final measurement and go unnoticed.
		if !current() {
			return updater.Closure{}, unknown
		}
		expiry, err := o.Work(ctx, cmd.Root)
		if err != nil {
			return updater.Closure{}, err
		}
		if routeBound && (routePresent != (expiry != nil) || expiry != nil && *expiry != routeExpiry) {
			return updater.Closure{}, unknown
		}
		routeBound, routePresent = true, expiry != nil
		now, ok := s.Clock.Milliseconds()
		if !ok || !current() {
			return updater.Closure{}, unknown
		}
		grant := updater.TaskGrant{NowMS: now}
		if expiry != nil {
			routeExpiry = *expiry
			grant.ExpiresMS = &routeExpiry
		}
		if !grant.Expired() {
			count, newest, err := o.Owner.LegacyTasks(ctx)
			if err != nil || !grant.Clear(count, newest) || !current() {
				return updater.Closure{}, unknown
			}
		}
		return o.Owner.ObserveOffline(ctx, release.HelperSelfIdentity{})
	}
	if vacant != nil && (!vacant() || !current()) {
		return nil, unknown
	}
	first, err := observe()
	if err != nil {
		return nil, err
	}
	prior, err := s.previous(ctx, &start{SettleCommand: cmd}, true)
	if err != nil {
		return nil, err
	}
	last, err := observe()
	if err != nil {
		return nil, err
	}
	held, ok := owners()
	if !ok || !current() {
		return nil, unknown
	}
	again, err := s.previous(ctx, &start{SettleCommand: cmd}, false)
	if err != nil {
		return nil, err
	}
	if again != prior || !current() {
		return nil, unknown
	}
	held.PreviousWriterGone = true
	held.PreviousHelperGone = true
	if vacant != nil && (prior.pending != "" || prior.ready.Digest != "" || prior.back != "" || !vacant() || !current()) {
		return nil, unknown
	}
	if !session.MaySettleLocally(held) || !last.Confirms(first) {
		return nil, unknown
	}
	// The package archive and the profile can both be changed by startup
	// recovery. Save their original state under the delivery claim. Do not
	// infer that the old observations survived a potentially long copy.
	if err := o.Backup.Preserve(ctx, cmd.Root, cmd.Slot, build, first); err != nil {
		return nil, errors.Join(unknown, err)
	}
	if !current() || vacant != nil && !vacant() {
		return nil, unknown
	}
	fresh, err := observe()
	if err != nil || !fresh.Confirms(first) {
		return nil, unknown
	}
	if _, ok := owners(); !ok || !current() {
		return nil, unknown
	}
	again, err = s.previous(ctx, &start{SettleCommand: cmd}, true)
	if err != nil || again != prior || !current() {
		return nil, unknown
	}
	got, err := s.settleOwned(ctx, cmd, &prior, vacant)
	if err != nil {
		return nil, err
	}
	if got == nil || got.Outcome == Asked || s.cleanup == nil || s.cleanup.Root == nil || !s.cleanup.Complete() || !current() {
		return nil, unknown
	}
	if err := o.Backup.Verify(ctx); err != nil || !current() {
		return nil, errors.Join(unknown, err)
	}
	after, err := observe()
	if err != nil || after != first || !current() {
		return nil, unknown
	}
	if _, ok := owners(); !ok || !current() {
		return nil, unknown
	}
	if !session.AdmitClosure(release.HelperSelfIdentity{}, first, after) {
		return nil, unknown
	}
	admitted = true
	return got, nil
}

// previous is a read-only observation under the delivery claim. Do not use
// read here: it can reconcile a download before the helper checks have run.
type previous struct {
	pending, receipt string
	written          int64
	ready            settled.Record
	rewritten        bool
	back             string
}

// A marker can require a second pass. Only our own acknowledged changes
// are allowed between passes. Keep watching the receipt behind an offer.
func (p *previous) advance(at *start) {
	if at.intent == nil {
		p.pending, p.written = "", 0
	}
	if at.pending == nil {
		p.back = ""
	}
	if at.ready && at.record.Digest != p.ready.Digest {
		p.ready = settled.Record{Digest: at.record.Digest}
		p.rewritten = true
	}
}

func (s *Service) confirmPrevious(ctx context.Context, at *start, want previous) error {
	got, err := s.previous(ctx, at, false)
	if err != nil {
		return err
	}
	if want.rewritten {
		want.rewritten = false
		// Keep returned the new digest but does not return the write time.
		want.ready.Written = got.ready.Written
	}
	if got != want || ctx.Err() != nil || !s.owner.Current(s.priorRoot()) {
		return delivery.Uncertain(settled.HelperUnconfirmed)
	}
	return nil
}

// Probe only on the first observation. Read ready last, after inspecting
// even a receipt hidden by an offer. Return the actual records alongside
// their comparable evidence so recovery cannot silently read a new set.
func (s *Service) previous(ctx context.Context, at *start, probe bool) (previous, error) {
	var p previous
	unknown := delivery.Uncertain(settled.HelperUnconfirmed)
	root := at.Root
	receipt, raw, err := s.Updates.Receipt(root)
	if err != nil {
		return p, unread(err)
	}
	if err := s.readStart(at); err != nil {
		return p, err
	}
	pending, digest := at.intent, at.intentDigest
	if pending != nil {
		f := pending.Folder
		if digest == "" || f == nil || f.Producer.PID <= 1 || f.Producer.Start == "" || probe && !s.Processes.Ended(ctx, f.Producer.PID, pending.Written) {
			return p, delivery.Uncertain(delivery.ProducerUnconfirmed)
		}
		p.pending, p.written = digest, pending.Written
	}
	gone := func(h *release.Helper) bool { return h != nil && h.PID > 1 && (!probe || s.Processes.Gone(ctx, h.PID)) }
	back := at.pending
	if back != nil {
		if back.Digest == "" {
			return p, unknown
		}
		p.back = back.Digest
		if back.Helper != nil {
			if !gone(back.Helper) {
				return p, unknown
			}
		} else if back.NotStartedAt == nil {
			return p, unknown
		}
	}
	if at.ready {
		ready, record := &at.kept, at.record
		if record.Digest == "" {
			return p, unknown
		}
		p.ready = record
		if ready.Helper != nil {
			if !gone(ready.Helper) {
				return p, unknown
			}
		} else if ready.Operation != nil {
			// A child may have started before its PID was recorded. Only the
			// existing reboot rule makes absence conclusive in this case.
			if back != nil || record.Written <= 0 || probe && !s.undispatched(&start{kept: *ready, record: record}) || s.journaled(root, *ready.Operation) {
				return p, unknown
			}
		}
	}
	if !at.ready {
		at.receipt, at.raw = receipt, raw
	}
	if receipt != nil {
		if len(raw) == 0 || receipt.Operation == nil || !gone(receipt.Helper) {
			return p, unknown
		}
		p.receipt = string(raw)
	}
	return p, nil
}
