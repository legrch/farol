//go:build darwin || linux

package updater

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/preservation"
	"github.com/legrch/farol/pkg/descriptor"
)

// Backup belongs to the single serialized callback below. Copies share the
// same observation and cannot renew it or choose a new destination.
type Backup struct{ state *backupState }
type backupState struct {
	owner                   *LocalOwners
	parent                  *os.File
	recoveryID              string
	origin                  context.Context
	app, profile, mutation  *os.File
	pair                    *preservation.Pair
	started, closed, failed bool
}

var _ client.LocalBackup = (*Backup)(nil)

// WithPreservation is called only after the explicit local route is claimed.
// The caller retains the empty or previously used destination parent. Each
// capture exclusively creates the wrapper named before host launch. A lost
// response leaves that locator unchanged and never reopens this owner.
func (o *LocalOwners) WithPreservation(ctx context.Context, parent *os.File, recoveryID string, run func(*Backup) error) (result error) {
	if o == nil || o.local == nil || o.local.preservationStarted {
		return fail(true)
	}
	o.local.preservationStarted = true
	if ctx == nil || ctx.Err() != nil || run == nil || parent == nil || !updater.ID(recoveryID) || o.local.state == nil || o.local.drain == nil || o.local.applications == nil || o.local.observation == nil {
		return fail(false)
	}
	if err := o.Check(ctx); err != nil {
		return err
	}
	held := *o
	s := &backupState{owner: &held, parent: parent, recoveryID: recoveryID, origin: ctx}
	defer func() {
		s.closed = true
		for _, file := range []*os.File{s.mutation, s.profile, s.app} {
			if file != nil {
				result = join(s.started, result, file.Close())
			}
		}
	}()
	backup := &Backup{state: s}
	result = run(backup)
	if result == nil && backup.RecoveryID() != recoveryID {
		return fail(s.started)
	}
	return result
}

// Owners returns the original claims for wiring this callback. The copy
// shares their lifetime without exposing a mutable pointer to our selector.
func (b *Backup) Owners() *LocalOwners {
	if b == nil || b.state == nil || b.state.closed || b.state.failed {
		return nil
	}
	held := *b.state.owner
	return &held
}

// Bound all disk traversal by both the operation and the original owner,
// even if an adapter supplies a different context after cancellation.
func (s *backupState) bound(ctx context.Context) (context.Context, func(), error) {
	if s.closed || s.failed || ctx == nil || ctx.Err() != nil || s.origin.Err() != nil || s.owner.local.origin.Err() != nil {
		return nil, nil, fail(s.started)
	}
	until, ok := s.owner.local.origin.Deadline()
	if !ok {
		return nil, nil, fail(false)
	}
	if limit, set := s.origin.Deadline(); set && limit.Before(until) {
		until = limit
	}
	active, cancel := context.WithDeadline(ctx, until)
	stop := context.AfterFunc(s.origin, cancel)
	end := context.AfterFunc(s.owner.local.origin, cancel)
	return active, func() { stop(); end(); cancel() }, nil
}

// Preserve captures the original slot as data. The profile is opened from
// its pinned state directory, and the slot from the held Applications.
func (b *Backup) Preserve(ctx context.Context, root, slot string, source release.Build, proof updater.Closure) error {
	if b == nil || b.state == nil || b.state.started {
		return fail(true)
	}
	s := b.state
	s.started = true
	active, finish, err := s.bound(ctx)
	if err != nil {
		s.failed = true
		return err
	}
	defer finish()
	s.failed = true
	o := s.owner
	l := o.local
	if root == "" || root != l.root || slot == "" || slot != l.slotPath || !proof.Confirms(proof) {
		return fail(false)
	}
	first, err := o.Source(active, source)
	if err != nil {
		return err
	}
	confirm := func(ctx context.Context) (updater.Closure, error) {
		// During ACK the sender already owns both lease gates. ObserveOffline
		// uses only the profile check then, and binds the actual child.
		return o.ObserveOffline(ctx, l.child)
	}
	if current, err := confirm(active); err != nil || !current.Confirms(proof) {
		return fail(false, err)
	}
	s.mutation, err = o.MutationDirectory(active)
	if err != nil {
		return err
	}
	open := func(dir *os.File, name, path string) (*os.File, error) {
		fd, err := unix.Openat(int(dir.Fd()), name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			return nil, err
		}
		return os.NewFile(uintptr(fd), path), nil
	}
	s.profile, err = open(l.state, "..", filepath.Dir(root))
	if err != nil {
		return err
	}
	if _, ok := descriptor.Named(int(s.profile.Fd()), "farol-state", int(l.state.Fd())); !ok {
		return fail(false)
	}
	s.app, err = open(l.applications, "Farol.app", slot)
	if err != nil {
		return err
	}
	s.pair, err = preservation.CaptureFor(active, preservation.Request{
		Applications: l.applications, Application: s.app, Profile: s.profile, Parent: s.parent, Mutation: s.mutation, Source: source, Proof: proof, Observe: confirm,
	}, s.recoveryID)
	if err != nil || s.pair == nil {
		return unsaved(err)
	}
	last, err := o.Source(active, source)
	if err != nil || last != first || active.Err() != nil {
		return fail(true, err)
	}
	s.failed = false
	return nil
}

// Observe may run inside the exchange's two lease gates. Reentering Check
// here would deadlock. ObserveOffline checks the actual profile, the current
// child and the original closed desktop on the correct side of the transfer.
func (b *Backup) Observe(ctx context.Context, child release.HelperSelfIdentity) (updater.Closure, error) {
	var zero updater.Closure
	if b == nil || b.state == nil || b.state.pair == nil {
		return zero, fail(true)
	}
	s := b.state
	active, finish, err := s.bound(ctx)
	if err != nil {
		s.failed = true
		return zero, err
	}
	defer finish()
	s.failed = true
	l := s.owner.local
	if err := s.owner.CheckProfile(active); err != nil {
		return zero, err
	}
	if err := handoff.CheckSettings(active, l.state, s.pair.SettingsSHA256()); err != nil {
		return zero, fail(true, err)
	}
	expiry, err := l.readers.InspectAfterDrain(active, l.state, s.pair.SettingsSHA256())
	if err != nil {
		return zero, fail(true, err)
	}
	if err := grantEnded(active, l.state, expiry); err != nil {
		return zero, fail(true, err)
	}
	proof, err := s.owner.ObserveOffline(active, child)
	if err != nil {
		return zero, err
	}
	if err := handoff.CheckSettings(active, l.state, s.pair.SettingsSHA256()); err != nil {
		return zero, fail(true, err)
	}
	if err := s.owner.CheckProfile(active); err != nil || active.Err() != nil {
		return zero, fail(true, err, active.Err())
	}
	s.failed = false
	return proof, nil
}

func (b *Backup) Verify(ctx context.Context) error {
	return b.verify(ctx, false)
}

// VerifySaved follows the original child's successful exit. The caller must
// independently check the live slot, journal and closure after this read.
func (b *Backup) VerifySaved(ctx context.Context) error {
	return b.verify(ctx, true)
}

func (b *Backup) verify(ctx context.Context, installed bool) error {
	if b == nil || b.state == nil || b.state.pair == nil {
		return fail(true)
	}
	s := b.state
	active, finish, err := s.bound(ctx)
	if err != nil {
		s.failed = true
		return err
	}
	defer finish()
	s.failed = true
	l := s.owner.local
	if installed != l.transferred || installed && (l.child.PID <= 1 || l.child.ProcessStart == "") {
		return fail(true)
	}
	check := func() error { return handoff.CheckSettings(active, l.state, s.pair.SettingsSHA256()) }
	if err := check(); err != nil {
		return fail(true, err)
	}
	verify := s.pair.Verify
	if installed {
		verify = s.pair.VerifySaved
	}
	if err := verify(active); err != nil || active.Err() != nil {
		return fail(true, err, active.Err())
	}
	if err := check(); err != nil {
		return fail(true, err)
	}
	s.failed = false
	return nil
}

// CheckInventory follows slow slot and closure observations. It uses only
// the saved trees and does not reenter either gate held during ACK.
func (b *Backup) CheckInventory(ctx context.Context) error {
	if b == nil || b.state == nil || b.state.pair == nil {
		return fail(true)
	}
	s := b.state
	active, finish, err := s.bound(ctx)
	s.failed = true
	if err != nil {
		return err
	}
	defer finish()
	if err := s.pair.CheckInventory(active); err != nil || active.Err() != nil {
		return fail(true, err, active.Err())
	}
	s.failed = false
	return nil
}

// RecoveryID names the original capture only during its live callback.
// Verify and VerifySaved separately check the saved directory and its contents.
func (b *Backup) RecoveryID() string {
	if b == nil || b.state == nil {
		return ""
	}
	s := b.state
	if s.closed || s.failed || !updater.ID(s.recoveryID) ||
		!s.pair.HoldsRoot(s.parent, updater.PairPrefix+s.recoveryID) {
		return ""
	}
	return s.recoveryID
}

// These values report what was saved. None is permission to restore.
func (b *Backup) Root() string {
	if b == nil || b.state == nil {
		return ""
	}
	return b.state.pair.Root()
}
func (b *Backup) SettingsSHA256() string {
	if b == nil || b.state == nil {
		return ""
	}
	return b.state.pair.SettingsSHA256()
}
func (b *Backup) ProfileDigest() string {
	if b == nil || b.state == nil {
		return ""
	}
	return b.state.pair.ProfileDigest()
}

// unsaved is a capture that failed. It stays uncertain, and a full disk is named.
func unsaved(err error) error {
	if full(err) {
		return errors.Join(delivery.Refuse(delivery.NoRoom), fail(true), err)
	}
	return errors.Join(fail(true), err)
}
