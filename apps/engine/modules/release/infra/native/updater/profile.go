package updater

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/install"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/probe"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	"github.com/legrch/farol/pkg/descriptor"
	"github.com/legrch/farol/pkg/profile"
)

// ProfileClaim is the existing lifetime lock held by a running engine.
// Boot wires the same non-creating lock to the one-shot initiator.
type ProfileClaim interface {
	Duplicate() (*os.File, error)
	Check() error
	Close() error
}

// ComputerDrain excludes new Computer effects and checks both live markers
// and records from previous releases for the duration of a local command.
type ComputerDrain interface {
	MutationDirectory(context.Context) (*os.File, error)
	Duplicate() (*os.File, error)
	Check(context.Context) error
	Close() error
}

// Initiator owns one replacement from outside the application. Copies share it.
type Initiator struct{ state *initiatorState }

type initiatorState struct {
	readers       func(string) handoff.WorkReaders
	drain         func(context.Context, string, func() error) (ComputerDrain, error)
	claim         func(context.Context, string) (ProfileClaim, error)
	refusePending func(profile.Binding) error
	waits         capability.UpdaterWaits
	open          func(pid int) (client.UpdaterProbe, error)
	quit          func(pid int) error
	// booted and image are the kernel's words for the start of this machine and
	// for the executable of a process.
	booted func() (int64, bool)
	image  func(ctx context.Context, pid int) (string, error)
	spent  atomic.Bool
}

func NewInitiator(claim func(context.Context, string) (ProfileClaim, error), refusePending func(profile.Binding) error, readers func(string) handoff.WorkReaders,
	drain func(context.Context, string, func() error) (ComputerDrain, error), waits capability.UpdaterWaits) *Initiator {
	return &Initiator{state: &initiatorState{claim: claim, refusePending: refusePending, readers: readers, drain: drain, waits: waits,
		open:   func(pid int) (client.UpdaterProbe, error) { return probe.New(pid) },
		quit:   func(pid int) error { return unix.Kill(pid, unix.SIGTERM) },
		booted: new(verification.Extractions).Booted, image: install.Processes{}.Resolve,
	}}
}

// slotted is the one installation of a home, and the build that it must hold.
type slotted struct {
	home, location string
	source         release.Build
	// admits is what the target asks of the installed build. files looks at the
	// selected package again.
	admits func(selection.Running) bool
	files  func(context.Context) error
	// alone refuses another installation of this home.
	alone func() error
	// session hears of an exclusion that nobody can account for.
	session *updater.ClosedCommand
}

// prepare gets the site under the promotion lease and returns until when the
// claim of the profile may be won. Zero is no such time: one claim, at once.
type prepare func(context.Context, client.ClosedSite) (time.Time, error)

// local finds the profile of that home by itself. No path, identity or asserted
// lock state comes from the request. Acquiring the locks does not prove that a
// previous helper or writer has exited.
func (s *initiatorState) local(ctx context.Context, at slotted, prepare prepare, run func(context.Context, *LocalOwners) error) error {
	if ctx == nil || s.claim == nil || s.drain == nil || s.refusePending == nil || s.readers == nil || prepare == nil || run == nil {
		return fail(false)
	}
	until, ok := ctx.Deadline()
	if !ok || bound(ctx, until, time.Now) != nil {
		return fail(false)
	}
	support := at.home + "/Library/Application Support/io.github.legrch.farol"
	entered := false
	err := route.WithParents(ctx, at.home, at.location, until, func(active context.Context, parents route.Parents) (result error) {
		// Pin the marker across the lifetime claim. A matching root alone does not
		// bind the Computer.
		witness, err := pinProfileBinding(active, support+"/farol-state/go-core")
		if err != nil {
			return coded(delivery.ProfileUnsafe, err)
		}
		defer func() { result = join(entered, result, witness.Close()) }()
		q, err := profile.Qualify(witness.binding)
		if err != nil {
			return coded(delivery.ProfileUnsafe, err)
		}
		defer func() { result = join(entered, result, q.Close()) }()
		computer, _, err := q.Roots()
		if err != nil {
			return coded(delivery.ProfileUnsafe, err)
		}
		graph := func(ctx context.Context) error {
			if err := parents.Reverify(ctx); err != nil {
				return coded(delivery.ProfileChanged, err)
			}
			current, _, err := q.Roots()
			if err != nil || current != computer {
				return coded(delivery.ProfileChanged, err)
			}
			if err := witness.Check(ctx); err != nil {
				return coded(delivery.ProfileChanged, err)
			}
			return nil
		}
		// Check the same pinned bytes before and under the lifetime claim.
		check := func(ctx context.Context) error {
			if err := graph(ctx); err != nil {
				return err
			}
			if err := s.refusePending(witness.binding); err != nil {
				return coded(delivery.OperationPending, err)
			}
			return graph(ctx)
		}
		readers := s.readers(witness.computerID)
		seen := &site{initiatorState: s, slotted: at, parents: parents, readers: readers, check: check, until: until}
		if err := seen.installed(active); err != nil {
			return err
		}
		return s.hold(active, parents, computer.Path, check, func(ctx context.Context, promotion *lock.Lease) (last time.Time, err error) {
			seen.promotion = promotion
			defer func() { err = join(false, err, seen.finish()) }()
			return prepare(ctx, seen)
		}, func(active context.Context, o *LocalOwners) error {
			offline, err := handoff.NewOffline(at.home, parents.Home, parents.State, handoff.Identity(parents.StateIdentity), until)
			if err != nil {
				return err
			}
			o.local.home = at.home
			o.local.root = support + "/installed-updates"
			o.local.slotPath = slotOf(at.home, at.location)
			o.local.state, o.local.update = parents.State, parents.Update
			o.local.readers = readers
			o.local.observation = newObservation(offline, until)
			o.local.session, o.local.alone = at.session, at.alone
			if err := s.exclude(active, o, support+"/farol-state"); err != nil {
				if failure.Marked(err) {
					// Not a refusal: the exclusion may stand, and nobody holds it.
					at.session.Unaccount()
					entered = true
					return fail(true, err)
				}
				return coded(delivery.WorkPending, err)
			}
			entered = true
			return run(active, o)
		})
	})
	if err != nil && !entered {
		// Only the route has no word of its own for what it could not open.
		return errors.Join(err, delivery.Refuse(delivery.ProfileUnsafe))
	}
	return join(entered, err)
}

// LocalOwners is borrowed synchronously for one local command. The lifetime
// claim stays with the initiator through exit observation. The original helper
// inherits promotion and slot together. Non-transferable duplicates of both
// exclude a desktop start and another installation until the initiator finishes
// its final checks.
type LocalOwners struct{ local *localOwnership }

type localOwnership struct {
	readers                        handoff.WorkReaders
	state, applications, update    *os.File
	drain                          ComputerDrain
	claim                          ProfileClaim
	process                        *OwnedProcess
	home, root, slotPath           string
	origin                         context.Context
	spent, exchanging, transferred bool
	preservationStarted            bool
	observation                    *observation
	enclosed                       func()
	session                        *updater.ClosedCommand
	alone                          func() error
	child                          release.HelperSelfIdentity
	checkProfile                   func(context.Context) error
	promotion                      *lock.Lease
	slot                           *lock.Slot
	identity                       release.HelperIdentity
}

// MutationDirectory lends the transient exclusion only while the whole
// original owner set is still held, before any transfer to a helper.
func (o *LocalOwners) MutationDirectory(ctx context.Context) (*os.File, error) {
	if o == nil || o.local == nil || o.local.drain == nil {
		return nil, fail(false)
	}
	if err := o.Check(ctx); err != nil {
		return nil, err
	}
	dir, err := o.local.drain.MutationDirectory(ctx)
	if err != nil || dir == nil {
		return nil, fail(false, err)
	}
	if err := o.Check(ctx); err != nil {
		return nil, join(false, err, dir.Close())
	}
	return dir, nil
}

// Check rechecks all owners before local effects. During StartOwned the
// transfer itself holds both lease gates: use CheckProfile inside that call.
func (o *LocalOwners) Check(ctx context.Context) error {
	if err := o.CheckProfile(ctx); err != nil {
		return err
	}
	if o.local.spent {
		return fail(true)
	}
	if err := o.local.promotion.Verify(ctx); err != nil {
		return err
	}
	if err := o.local.slot.Verify(ctx); err != nil {
		return err
	}
	if o.local.alone != nil {
		if err := o.local.alone(); err != nil {
			return err
		}
	}
	return o.CheckProfile(ctx)
}

// CheckProfile also works after the two leases have moved to the child.
func (o *LocalOwners) CheckProfile(ctx context.Context) error {
	if o == nil || o.local == nil || o.local.checkProfile == nil || ctx == nil {
		return fail(false)
	}
	if v := o.local.observation; v != nil && v.failed {
		return fail(o.local.spent)
	}
	if err := o.local.checkProfile(ctx); err != nil {
		return err
	}
	if o.local.drain == nil {
		return nil
	}
	if err := o.local.drain.Check(ctx); err != nil {
		return err
	}
	return o.local.checkProfile(ctx)
}

// exclude derives the launch directory from the already-held profile. The
// callback rechecks that graph after Computer opens its root, before it
// creates an exclusion. The drain outlives the original process observations.
func (s *initiatorState) exclude(ctx context.Context, o *LocalOwners, state string) error {
	if o.local.state == nil || o.local.drain != nil || s.drain == nil {
		return fail(false)
	}
	current := func() error {
		if err := o.Check(ctx); err != nil {
			return err
		}
		held, err := o.local.state.Stat()
		if err != nil {
			return err
		}
		named, err := os.Lstat(state)
		if err != nil || !named.IsDir() || !os.SameFile(held, named) {
			return fail(false, err)
		}
		return nil
	}
	if err := current(); err != nil {
		return err
	}
	held, err := s.drain(ctx, state, current)
	if err != nil || held == nil {
		return fail(false, err)
	}
	o.local.drain = held
	return o.Check(ctx)
}

// claimBefore asks for the lifetime lock at once, and again while another holds
// it: an engine ends just after its desktop. Every other refusal is final. last
// is the end of the Quit, and a claim that was won after it is given back. A zero
// last is a desktop that was closed already, whose engine is not waited for.
func (s *initiatorState) claimBefore(ctx context.Context, computer string, last time.Time) (ProfileClaim, error) {
	late := func(margin time.Duration) bool { return !last.IsZero() && !time.Now().Add(margin).Before(last) }
	for {
		if late(0) {
			return nil, coded(delivery.ProfileBusy, context.DeadlineExceeded)
		}
		claim, err := s.claim(ctx, computer)
		if err == nil && claim != nil {
			if late(0) {
				return nil, coded(delivery.ProfileBusy, context.DeadlineExceeded, claim.Close())
			}
			return claim, nil
		}
		if !descriptor.Held(err) {
			return nil, coded(delivery.ProfileUnsafe, err)
		}
		if last.IsZero() || late(promotionPause) {
			return nil, coded(delivery.ProfileBusy, err)
		}
		if ended := (Clock{}).Sleep(ctx, promotionPause); ended != nil {
			return nil, coded(delivery.ProfileBusy, err, ended)
		}
	}
}

// hold takes the promotion lease before the claim of the profile. Every lock is
// asked for without waiting, so this order cannot block a desktop, which holds
// its profile already.
func (s *initiatorState) hold(ctx context.Context, p route.Parents, computer string, check func(context.Context) error,
	prepare func(context.Context, *lock.Lease) (time.Time, error), run func(context.Context, *LocalOwners) error) (result error) {
	until, ok := ctx.Deadline()
	if !ok || bound(ctx, until, time.Now) != nil {
		return fail(false)
	}
	if err := check(ctx); err != nil {
		return err
	}
	entered := false
	promotion, err := lock.AcquirePromotion(ctx, lock.Directory{File: p.State, Identity: lock.Identity(p.StateIdentity)}, until)
	if err != nil {
		if leaseHeld(err) {
			return coded(delivery.PromotionBusy, err)
		}
		return err
	}
	defer func() { result = join(entered, result, promotion.Close()) }()
	last, err := prepare(ctx, promotion)
	if err != nil {
		return err
	}
	claim, err := s.claimBefore(ctx, computer, last)
	if err != nil {
		return err
	}
	defer func() { result = join(entered, result, claim.Close()) }()
	o := &LocalOwners{local: &localOwnership{origin: ctx, applications: p.Applications, claim: claim, checkProfile: func(active context.Context) error {
		if err := bound(active, until, time.Now); err != nil {
			return err
		}
		if err := bound(ctx, until, time.Now); err != nil {
			return err
		}
		if err := claim.Check(); err != nil {
			return err
		}
		if err := check(active); err != nil {
			return err
		}
		return join(false, claim.Check(), bound(active, until, time.Now), bound(ctx, until, time.Now))
	}}}
	if err = o.CheckProfile(ctx); err != nil {
		return err
	}
	o.local.promotion = promotion
	if err = o.local.promotion.WithFile(ctx, func(_ *os.File, id lock.Identity) error {
		o.local.identity = release.HelperIdentity(id)
		return o.CheckProfile(ctx)
	}); err != nil {
		return err
	}
	o.local.slot, err = lock.AcquireSlot(ctx, lock.Directory{File: p.Applications, Identity: lock.Identity(p.ApplicationsIdentity)}, until)
	if err != nil {
		// Another installer is at this place.
		return coded(delivery.OperationPending, err)
	}
	defer func() { result = join(entered, result, o.local.slot.Close()) }()
	// These are the same locked descriptions, not a second acquisition. Their
	// independent gates are usable inside StartOwned and after the child exits:
	// until the final checks are over no desktop may start on this profile, and
	// no other one may change the installation.
	admission, err := o.local.promotion.Retain(ctx)
	if err != nil {
		return err
	}
	defer func() { result = join(entered, result, admission.Close()) }()
	verification, err := o.local.slot.Retain(ctx)
	if err != nil {
		return err
	}
	defer func() { result = join(entered, result, verification.Close()) }()
	checkProfile := o.local.checkProfile
	o.local.checkProfile = func(active context.Context) error {
		if err := checkProfile(active); err != nil {
			return err
		}
		if err := admission.Verify(active); err != nil {
			return err
		}
		return verification.Verify(active)
	}
	if err = o.Check(ctx); err != nil {
		return err
	}
	defer func() {
		if o.local.drain != nil {
			err := o.local.drain.Close()
			if failure.Marked(err) {
				o.local.session.Unaccount()
			}
			result = join(true, result, err)
		}
	}()
	defer func() {
		if o.local.enclosed != nil {
			o.local.enclosed()
		}
	}()
	// Unblock request/ACK/continuation first. Cleanup retains these owners
	// until the original process observations have actually returned.
	defer func() { result = join(true, result, o.local.observation.finish()) }()
	// Exchange has closed its pipes. A lost ACK, a failed post-continue
	// check or a cancelled WaitClosed cannot let us give up the profile
	// while the original child may still be applying the update. Only
	// cleanup outlives the deadline. No late result can become success.
	defer func() {
		if process := o.local.process; process != nil {
			result = join(true, result, process.Join(context.WithoutCancel(ctx)))
			if result == nil {
				result = join(true, o.CheckProfile(ctx))
			}
		}
	}()
	entered = true
	result = run(ctx, o)
	if !o.local.spent {
		return join(true, result, o.Check(ctx))
	}
	if !o.local.transferred {
		return fail(true, result)
	}
	return join(true, result, o.CheckProfile(ctx))
}

// LeaseIdentity is captured from the acquired promotion file, never a request.
func (o *LocalOwners) LeaseIdentity(ctx context.Context) (release.HelperIdentity, error) {
	if err := o.Check(ctx); err != nil {
		return release.HelperIdentity{}, err
	}
	return o.local.identity, nil
}

// Enclose takes over a claim that was made under these. It is released before
// them and after the original child was joined, also when that outlives the
// command.
func (o *LocalOwners) Enclose(ctx context.Context, release func()) error {
	if err := o.Check(ctx); err != nil {
		return err
	}
	if release == nil || o.local.enclosed != nil {
		return fail(false)
	}
	o.local.enclosed = release
	return nil
}

// Sender is for the same synchronous local callback as Check. It never
// exposes the owning descriptors or accepts a caller-selected executable.
func (o *LocalOwners) Sender(process *OwnedProcess) client.OwnedExchange {
	if process == nil {
		return localExchange{owners: o}
	}
	owned := *process
	return localExchange{owners: o, process: &owned, start: func(active context.Context, build release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
		if err := o.CheckProfile(active); err != nil {
			return release.HelperSelfIdentity{}, err
		}
		return startWithProfile(active, o.local.claim, o.local.drain, files, func(inherited []*os.File) (release.HelperSelfIdentity, error) {
			if err := o.CheckProfile(active); err != nil {
				return release.HelperSelfIdentity{}, err
			}
			return owned.Start(active, build, inherited)
		})
	}}
}

type heldClaim interface{ Duplicate() (*os.File, error) }

// startWithProfile duplicates only the already held descriptions. The
// initiator keeps both originals through ACK and Wait. A child surviving
// the initiator keeps exclusion by its own references, without any unlock.
func startWithProfile(ctx context.Context, profile, members heldClaim, files []*os.File,
	start func([]*os.File) (release.HelperSelfIdentity, error)) (child release.HelperSelfIdentity, result error) {
	if ctx == nil || ctx.Err() != nil || profile == nil || members == nil || start == nil || len(files) != 7 || files[4] != nil || files[5] != nil {
		return child, fail(false)
	}
	inherited := append([]*os.File(nil), files...)
	started := false
	for i, claim := range []heldClaim{profile, members} {
		file, err := claim.Duplicate()
		if err != nil || file == nil {
			return child, fail(false, err)
		}
		defer func() { result = join(started, result, file.Close()) }()
		inherited[i+4] = file
	}
	if ctx.Err() != nil {
		return child, fail(false, ctx.Err())
	}
	started = true
	return start(inherited)
}

type localExchange struct {
	owners  *LocalOwners
	process *OwnedProcess
	start   func(context.Context, release.Build, []*os.File) (release.HelperSelfIdentity, error)
}

func (x localExchange) Exchange(ctx context.Context, request []byte, lease release.HelperIdentity, target release.Build,
	inspect func(context.Context) error, before func(context.Context, release.HelperSelfIdentity) error,
	confirm func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error)) error {
	o := x.owners
	if o == nil || o.local == nil || o.local.spent {
		return fail(true)
	}
	s := o.local
	err := o.Check(ctx)
	s.spent = true
	if err != nil || x.start == nil || lease != s.identity || inspect == nil || before == nil || confirm == nil {
		return fail(false, err)
	}
	// StartOwned holds both gates. Reentering Check here would deadlock.
	sender := OwnedSender{Promotion: s.promotion, Slot: s.slot, Start: func(active context.Context, build release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
		// Retain the exchange's own process before the first launch attempt,
		// even if identification fails before the request can be sent.
		s.process = x.process
		return x.start(active, build, files)
	}}
	// Preserve the original cancellation throughout pipe I/O even when
	// the exchange caller supplies an independent context.
	until, _ := s.origin.Deadline()
	active, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	stop := context.AfterFunc(s.origin, cancel)
	defer stop()
	s.exchanging = true
	defer func() { s.exchanging = false }()
	err = sender.Exchange(active, request, lease, target, func(active context.Context) error {
		if err := o.CheckProfile(active); err != nil {
			return err
		}
		if err := inspect(active); err != nil {
			return err
		}
		return o.CheckProfile(active)
	}, func(active context.Context, child release.HelperSelfIdentity) error {
		if err := o.CheckProfile(active); err != nil {
			return err
		}
		s.child = child
		if err := before(active, child); err != nil {
			return err
		}
		return o.CheckProfile(active)
	}, func(active context.Context, child release.HelperSelfIdentity, ack []byte) ([]byte, error) {
		if err := o.CheckProfile(active); err != nil {
			return nil, err
		}
		frame, err := confirm(active, child, ack)
		if err != nil {
			return nil, err
		}
		return frame, o.CheckProfile(active)
	})
	if err == nil {
		err = o.CheckProfile(active)
	}
	s.transferred = err == nil
	return err
}
