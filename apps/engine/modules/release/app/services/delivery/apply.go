package delivery

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/install"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/settled"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

// LocalUpdate runs inside one borrowed, already closed profile. It neither
// chooses a route nor acquires a second lifetime or installation lease.
type LocalUpdate struct {
	Offline  Offline
	Encode   func(release.HelperRequest) ([]byte, error)
	Parser   capability.HelperRequestParser
	Transfer capability.ClosedTransfer
}

type ApplyCommand struct {
	RecoveryID string
	Session    *updater.ClosedCommand
	Source     release.Build
	Path       string
	Manifest   []byte
	// Report, when set, hears how far the update came. It cannot stop it.
	Report func(updater.Stage)
}

type ApplyResult struct {
	RecoveryID, ProfileDigest string
	Operation                 release.Operation
	Helper                    release.HelperSelfIdentity
}

// Apply accepts only a new local offer. A non-idle recovery, a lost write or
// an interrupted handoff never turns into a second launch or a replacement.
func (u LocalUpdate) Apply(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	session := cmd.Session
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	if !session.BeginInspection() {
		return nil, unknown
	}
	defer session.AbandonLocal()
	return u.applyInspected(ctx, cmd)
}

func (u LocalUpdate) applyInspected(ctx context.Context, cmd ApplyCommand) (*ApplyResult, error) {
	session := cmd.Session
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	o := u.Offline
	s := o.Service
	owner, ok := o.Owner.(client.LocalUpdateOwner)
	backup, held := o.Backup.(client.LocalBackup)
	if !ok || !held || !updater.ID(cmd.RecoveryID) || s == nil || s.ID == nil || ctx == nil || ctx.Err() != nil || u.Encode == nil || u.Parser == nil || u.Transfer == nil || cmd.Path == "" || cmd.Source.Digest == "" {
		return nil, delivery.Refuse(delivery.PackageRefused)
	}
	target, ok := s.Image.(client.LocalImage)
	manifest, valid := selection.ReadPublished(cmd.Manifest, s.Pin)
	if !ok || !valid {
		return nil, delivery.Refuse(delivery.PackageRefused)
	}
	raw := append([]byte(nil), cmd.Manifest...)
	image := target.Image()
	if !target.Approves(ctx, image, manifest) {
		return nil, delivery.Refuse(delivery.PackageRefused)
	}
	home, root, slot, running, err := owner.LocalSource(ctx, cmd.Source)
	if err != nil || home == "" || root == "" || slot != image.Slot || running.Version != cmd.Source.Version || running.BuildID != cmd.Source.BuildID ||
		running.Artifact != cmd.Source.Digest || running.Channel != manifest.Channel || !running.Installed.Precedes(manifest) {
		return nil, errors.Join(delivery.Uncertain(settled.SourceUnconfirmed), err)
	}
	location, ok := locationOf(slot, home)
	if !ok {
		return nil, unknown
	}
	// One claim lasts from the first observation until the original helper has
	// ended: no other import can enter between two steps or during the exchange.
	// Should this process die, the helper excludes every engine by the claims of
	// the profile that it inherited, and an engine takes those before this one.
	leave, err := s.span(ctx, root)
	if err != nil {
		return nil, err
	}
	if err := owner.Enclose(ctx, leave); err != nil {
		leave()
		return nil, errors.Join(unknown, err)
	}
	start := SettleCommand{Root: root, Slot: slot, Running: running, Source: &Source{Digest: cmd.Source.Digest, Image: image}}
	// A first import may not retire an existing offer or consume another
	// operation's recovery marker just to obtain an idle state.
	vacant := func() bool { return owner.CheckVacant(ctx, root, slot) == nil }
	state, err := o.settleInspected(ctx, start, session, vacant)
	if err != nil {
		return nil, err
	}
	proof, ok := session.Admission()
	if !ok || state == nil || state.Outcome != Idle || state.BlockedBy != "" {
		return nil, unknown
	}
	recoveryID, profileDigest := backup.RecoveryID(), backup.ProfileDigest()
	if recoveryID != cmd.RecoveryID || !install.HexString(profileDigest, 64) {
		return nil, unknown
	}
	samePair := func() bool {
		return backup.RecoveryID() == recoveryID && backup.ProfileDigest() == profileDigest
	}
	current := func() bool {
		now, err := backup.Observe(ctx, release.HelperSelfIdentity{})
		return err == nil && now.Confirms(proof) && target.Retains(ctx) && samePair() && ctx.Err() == nil
	}
	if !current() {
		return nil, unknown
	}
	// Settlement verified the bytes before its final source observations.
	// Recheck both saved trees after those observations, before import.
	if err := backup.CheckInventory(ctx); err != nil || !samePair() || ctx.Err() != nil {
		return nil, errors.Join(unknown, err)
	}
	offer, err := s.importChecked(ctx, ImportCommand{Start: start, Path: cmd.Path, Manifest: raw}, vacant)
	if err != nil {
		return nil, err
	}
	if offer == nil || offer.Manifest != manifest || !current() {
		return nil, unknown
	}
	id := s.ID()
	if !updater.ID(id) {
		return nil, unknown
	}
	if err := s.verifyImported(ctx, start, *offer); err != nil {
		return nil, err
	}
	if !current() {
		return nil, unknown
	}
	prepared, err := s.Prepare(ctx, PrepareCommand{Root: root, Slot: slot, Version: running.Version, BuildVersion: running.BuildVersion, BuildID: running.BuildID, Digest: cmd.Source.Digest, OperationID: id, Record: offer.Record})
	if err != nil || prepared == nil || prepared.Record == "" {
		return nil, errors.Join(unknown, err)
	}
	lease, err := owner.LeaseIdentity(ctx)
	if err != nil || lease.Device == "" || lease.Inode == "" {
		return nil, errors.Join(unknown, err)
	}
	if err := backup.Verify(ctx); err != nil || !current() {
		return nil, errors.Join(unknown, err)
	}
	// Leave a recoverable preparation until the entire request is available.
	// An intent without a PID is ambiguous to a new owner until reboot.
	op := release.Operation{ID: id, Source: cmd.Source, Target: release.Build{Version: manifest.Version, BuildID: manifest.BuildID, Digest: manifest.ArtifactSha256}}
	staged := prepared.staged
	if prepared.operation != op || staged.Device == "" || staged.Inode == "" || staged.Birth == "" || !current() {
		return nil, unknown
	}
	request := release.HelperRequest{
		Schema: "farol.installed-update/1", Action: "apply", Home: home, InstallLocation: &location,
		OperationID: op.ID, Source: release.HelperBuild(op.Source), Target: release.HelperBuild(op.Target),
		Drain: release.HelperDrain{Status: "reconciled", AcceptedSource: op.Source.BuildID, AcceptedTarget: op.Target.BuildID},
		PID:   proof.Desktop.PID, ProcessStart: proof.Desktop.ProcessStart, WaitSeconds: 120,
		Predecessor: &proof.Receipt, LeaseIdentity: &lease,
		StagedIdentity: release.HelperIdentity{Device: staged.Device, Inode: staged.Inode}, StagedBirth: staged.Birth,
	}
	wire := request
	place, receipt, leaseID := location, proof.Receipt, lease
	wire.InstallLocation, wire.Predecessor, wire.LeaseIdentity = &place, &receipt, &leaseID
	input, err := u.Encode(wire)
	if err != nil || len(input) == 0 || len(input) > 8192 {
		return nil, errors.Join(unknown, err)
	}
	input = append([]byte(nil), input...)
	parsed, err := u.Parser.Parse(ctx, append([]byte(nil), input...))
	if err != nil || !sameClosedRequest(parsed, request) || !current() {
		return nil, errors.Join(unknown, err)
	}
	intent, err := s.DispatchIntent(ctx, DispatchIntentCommand{Root: root, Slot: slot, Version: running.Version, BuildID: running.BuildID, OperationID: id, Record: prepared.Record})
	if err != nil || intent == nil || intent.Record == "" || intent.Record == prepared.Record || intent.operation != op || intent.staged != staged {
		return nil, errors.Join(unknown, err)
	}
	observer := &localObserver{
		Handoff: &Handoff{Service: s, Root: root, Slot: slot, Home: home, Observe: backup.Observe},
		backup:  backup, samePair: samePair, target: target, operation: op, proof: proof, intent: intent.Record,
	}
	helper, err := u.Transfer.Complete(ctx, session, input, intent.Record, observer)
	if err != nil && !session.Unsettled() {
		return nil, errors.Join(delivery.Refuse(settled.HelperRefused), err)
	}
	unknown = delivery.Uncertain(delivery.CompletionUnconfirmed)
	if err != nil || helper.PID <= 1 || helper.ProcessStart == "" || helper != observer.verified || !samePair() || ctx.Err() != nil {
		return nil, errors.Join(unknown, err)
	}
	return &ApplyResult{Operation: op, Helper: helper, RecoveryID: recoveryID, ProfileDigest: profileDigest}, nil
}

// locationOf is the helper's word for the one of the two places that it knows.
func locationOf(slot, home string) (string, bool) {
	switch slot {
	case sharedSlot:
		return "shared", true
	case home + "/Applications/Farol.app":
		return "legacy", true
	}
	return "", false
}

// Compare pointed-to values independently of allocation by the wire codec.
func sameClosedRequest(got, expected release.HelperRequest) bool {
	if got.InstallLocation == nil || *got.InstallLocation != *expected.InstallLocation ||
		got.Predecessor == nil || *got.Predecessor != *expected.Predecessor ||
		got.LeaseIdentity == nil || *got.LeaseIdentity != *expected.LeaseIdentity {
		return false
	}
	got.InstallLocation, got.Predecessor, got.LeaseIdentity = expected.InstallLocation, expected.Predecessor, expected.LeaseIdentity
	return got == expected
}

// Import discards its temporary extraction. Reopen only the exact published
// archive under a new delivery claim, without running recovery a second time.
func (s *Service) verifyImported(ctx context.Context, initial SettleCommand, offer ImportResult) error {
	leave, err := s.enter(ctx, initial.Root)
	if err != nil {
		return err
	}
	defer leave()
	unknown := delivery.Uncertain(delivery.ReadyUnknown)
	same := func() bool {
		kept, record, err := s.Updates.Ready(initial.Root)
		if err != nil || kept == nil || offer.Record == "" || record.Digest != offer.Record || kept.ID != offer.ID ||
			kept.Handle != offer.Handle || kept.Operation != nil || kept.Preparation != nil || kept.Helper != nil || kept.ArchiveGone() {
			return false
		}
		at := &start{SettleCommand: initial, kept: *kept, record: record, ready: true}
		if s.admit(at) != nil || at.manifest != offer.Manifest {
			return false
		}
		if pending, _, err := s.Records.PendingRecord(initial.Root); err != nil || pending != nil {
			return false
		}
		return s.owner.Current(s.priorRoot()) && ctx.Err() == nil
	}
	if !same() {
		return unknown
	}
	verified, err := s.Verify(ctx, VerifyCommand{Root: initial.Root, ID: offer.ID, Handle: offer.Handle, Manifest: offer.Manifest, Image: initial.Source.Image})
	if err != nil {
		return err
	}
	if verified == nil || verified.App == "" || !same() {
		return unknown
	}
	return nil
}

// The ACK is the last point before the child can exchange the slot.
// The original leases are already held by the sender here.
type localObserver struct {
	*Handoff
	samePair  func() bool
	backup    client.LocalBackup
	target    client.LocalImage
	operation release.Operation
	proof     updater.Closure
	intent    string
	checked   bool
	verified  release.HelperSelfIdentity
}

// Finish calls Installed after waiting for the original helper. Validate the
// saved source first: the final slot, journal, ready and closure observations
// must follow that potentially long read, while the parent still holds the slot.
func (o *localObserver) Installed(ctx context.Context, op release.Operation, record string, child release.HelperSelfIdentity) (updater.Closure, error) {
	unknown := delivery.Uncertain(settled.PreparationUnknown)
	if o.checked || op != o.operation || record == "" || record == o.intent || child.PID <= 1 || child.ProcessStart == "" {
		return updater.Closure{}, unknown
	}
	o.checked = true
	if err := o.backup.VerifySaved(ctx); err != nil {
		return updater.Closure{}, errors.Join(unknown, err)
	}
	handoff := o.observing(true)
	proof, err := handoff.Installed(ctx, op, record, child)
	if err != nil {
		return updater.Closure{}, errors.Join(unknown, err)
	}
	o.verified = child
	return proof, nil
}

func (o *localObserver) Inspect(ctx context.Context, r release.HelperRequest, record string, child release.HelperSelfIdentity, ack bool) (updater.Closure, error) {
	if ack {
		if err := o.backup.Verify(ctx); err != nil {
			return updater.Closure{}, err
		}
	}
	if !o.target.Retains(ctx) {
		return updater.Closure{}, delivery.Uncertain(settled.PreparationUnknown)
	}
	handoff := o.observing(ack)
	return handoff.Inspect(ctx, r, record, child, ack)
}

// Each observation has its own final check under the same delivery claim.
// The saved inventory is required at ACK and after the original helper exits.
func (o *localObserver) observing(inventory bool) Handoff {
	h := *o.Handoff
	h.finish = func(ctx context.Context, proof updater.Closure) error {
		unknown := delivery.Uncertain(settled.PreparationUnknown)
		if !proof.Confirms(o.proof) || !o.target.Retains(ctx) || !o.samePair() || ctx.Err() != nil {
			return unknown
		}
		if inventory {
			if err := o.backup.CheckInventory(ctx); err != nil || !o.samePair() || ctx.Err() != nil {
				return errors.Join(unknown, err)
			}
		}
		return nil
	}
	return h
}
