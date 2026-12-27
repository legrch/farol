package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"github.com/legrch/farol/pkg/descriptor"
	"golang.org/x/sys/unix"
)

type lifetimeFixture struct {
	closed   int
	changed  bool
	closeErr error
}

func (f *lifetimeFixture) Duplicate() (*os.File, error) { return nil, errors.New("no profile file") }
func (f *lifetimeFixture) Check() error {
	if f.closed != 0 || f.changed {
		return errors.New("profile changed")
	}
	return nil
}
func (f *lifetimeFixture) Close() error { f.closed++; return f.closeErr }

// Use real private directory descriptions, promotion and slot locks. Profile
// qualification, the lifetime lock and the outer pinned walk are stand-ins.
func localFixture(t *testing.T) (route.Parents, string) {
	t.Helper()
	state, apps := t.TempDir(), t.TempDir()
	for _, path := range []string{state, apps} {
		if err := os.Chmod(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(state, "promotion.lease"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	var p route.Parents
	p.State, p.StateIdentity = borrowedState(t, state)
	p.Applications, p.ApplicationsIdentity = borrowedState(t, apps)
	return p, state
}

func unprepared(context.Context, *lock.Lease) (time.Time, error) { return time.Time{}, nil }

func TestInitiatorOrderedExclusion(t *testing.T) {
	for _, obstacle := range []string{"none", "engine", "promotion", "preparation", "slot", "changed profile", "changed route", "changed lease", "close", "cancel"} {
		t.Run(obstacle, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			until, _ := ctx.Deadline()
			p, state := localFixture(t)
			lease := lock.Directory{File: p.State, Identity: lock.Identity(p.StateIdentity)}
			slot := lock.Directory{File: p.Applications, Identity: lock.Identity(p.ApplicationsIdentity)}
			occupied := func(wantLease, wantSlot bool) {
				t.Helper()
				l, le := lock.AcquirePromotion(t.Context(), lease, until)
				if l != nil {
					defer l.Close()
				}
				s, se := lock.AcquireSlot(t.Context(), slot, until)
				if s != nil {
					defer s.Close()
				}
				if (le != nil) != wantLease || (se != nil) != wantSlot {
					t.Fatalf("wrong exclusion: lease %v slot %v", le, se)
				}
			}
			f := &lifetimeFixture{}
			lost := errors.New("lost close")
			if obstacle == "close" {
				f.closeErr = lost
			}
			if obstacle == "promotion" {
				release := holdPromotion(t, state)
				defer release()
			}
			if obstacle == "slot" {
				other, err := lock.AcquireSlot(ctx, slot, until)
				if err != nil {
					t.Fatal(err)
				}
				defer other.Close()
			}
			claims, runs := 0, 0
			s := initiatorState{claim: func(active context.Context, computer string) (ProfileClaim, error) {
				claims++
				if active != ctx || computer != "computer" {
					t.Fatal("wrong lifetime input")
				}
				occupied(true, obstacle == "slot")
				if obstacle == "engine" {
					return nil, errors.New("busy")
				}
				return f, nil
			}}
			var saved *LocalOwners
			changed := false
			check := func(context.Context) error {
				if changed {
					return errors.New("route changed")
				}
				return nil
			}
			prepared := 0
			err := s.hold(ctx, p, "computer", check, func(active context.Context, promotion *lock.Lease) (time.Time, error) {
				prepared++
				if claims != 0 || promotion.Verify(active) != nil {
					t.Fatal("prepared without the lease alone")
				}
				if obstacle == "preparation" {
					return time.Time{}, errors.New("refused")
				}
				return time.Time{}, nil
			}, func(active context.Context, o *LocalOwners) error {
				runs++
				saved = o
				occupied(true, true)
				id, err := o.LeaseIdentity(active)
				if err != nil || id.Device == "" || id.Inode == "" || f.closed != 0 {
					t.Fatal("owner not held", err)
				}
				switch obstacle {
				case "changed profile":
					f.changed = true
				case "changed route":
					changed = true
				case "changed lease":
					name := filepath.Join(state, "promotion.lease")
					if err := os.Rename(name, name+".prior"); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(name, nil, 0600); err != nil {
						t.Fatal(err)
					}
				case "cancel":
					cancel()
					if o.CheckProfile(context.Background()) == nil {
						t.Fatal("renewed cancelled owner")
					}
				}
				return nil
			})
			wantPrepared, wantClaims, wantRuns, wantCloses := 1, 1, 1, 1
			switch obstacle {
			case "engine":
				wantRuns, wantCloses = 0, 0
			case "promotion":
				wantPrepared, wantClaims, wantRuns, wantCloses = 0, 0, 0, 0
			case "preparation":
				wantClaims, wantRuns, wantCloses = 0, 0, 0
			case "slot":
				wantRuns = 0
			case "close":
				if !errors.Is(err, lost) {
					t.Fatal("lost cleanup error")
				}
			}
			if prepared != wantPrepared || claims != wantClaims || runs != wantRuns || f.closed != wantCloses || (err == nil) != (obstacle == "none") {
				t.Fatalf("claims=%d runs=%d closes=%d err=%v", claims, runs, f.closed, err)
			}
			if saved != nil && saved.CheckProfile(t.Context()) == nil {
				t.Fatal("profile escaped")
			}
			occupied(obstacle == "promotion", obstacle == "slot")
		})
	}
}

func TestInitiatorDoesNotReplayAMismatchedLease(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, _ := localFixture(t)
	f := &lifetimeFixture{}
	s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return f, nil }}
	entered := 0
	err := s.hold(ctx, p, "computer", func(context.Context) error { return nil }, unprepared, func(active context.Context, o *LocalOwners) error {
		copy := *o
		id, err := o.LeaseIdentity(active)
		if err != nil {
			t.Fatal(err)
		}
		wrong := id
		wrong.Inode += "0"
		process := NewOwnedProcess(nil)
		for _, attempt := range []struct {
			owner *LocalOwners
			id    release.HelperIdentity
		}{{o, wrong}, {&copy, id}} {
			err = attempt.owner.Sender(process).Exchange(active, nil, attempt.id, release.Build{},
				func(context.Context) error { entered++; return nil },
				func(context.Context, release.HelperSelfIdentity) error { t.Fatal("request"); return nil },
				func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) {
					t.Fatal("ack")
					return nil, nil
				})
			if err == nil || process.state.attempted.Load() || attempt.owner.Check(active) == nil {
				t.Fatal("authority after refusal")
			}
		}
		return nil // caller cannot swallow a failed transfer
	})
	if err == nil || entered != 0 || f.closed != 1 {
		t.Fatal(err, entered, f.closed)
	}
}

func TestClaimIsAskedAgainOnlyWhileAnotherHoldsIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lifetime")
	free := errors.New("the profile was changed")
	for _, tc := range []struct {
		name    string
		ends    int // the holder is gone after this many refusals
		wait    time.Duration
		err     error
		code    delivery.Code
		claims  int
		stopped bool
		takes   time.Duration // the length of one claim
		closed  int
	}{
		{name: "free", claims: 1},
		{name: "the engine ends after its desktop", ends: 3, wait: 5 * time.Second, claims: 4},
		{name: "the engine stays", ends: 1 << 30, wait: 60 * time.Millisecond, code: delivery.ProfileBusy},
		{name: "an engine without a desktop", ends: 1 << 30, code: delivery.ProfileBusy, claims: 1},
		{name: "won after the end", wait: 60 * time.Millisecond, takes: 90 * time.Millisecond, code: delivery.ProfileBusy, claims: 1, closed: 1},
		{name: "nothing is left of the time", wait: -time.Second, code: delivery.ProfileBusy},
		{name: "another refusal", ends: 1 << 30, wait: 5 * time.Second, err: free, code: delivery.ProfileUnsafe, claims: 1},
		{name: "cancelled", ends: 1 << 30, wait: 5 * time.Second, code: delivery.ProfileBusy, claims: 1, stopped: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			holder, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
			if err != nil {
				t.Fatal(err)
			}
			defer holder.Close()
			if err := unix.Flock(int(holder.Fd()), unix.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			f, claims := &lifetimeFixture{}, 0
			s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) {
				claims++
				time.Sleep(tc.takes)
				if tc.stopped {
					cancel()
				}
				if tc.err != nil {
					return nil, tc.err
				}
				if claims > tc.ends {
					_ = holder.Close()
				}
				next, err := os.Open(path)
				if err != nil {
					return nil, err
				}
				defer next.Close()
				if err := descriptor.Flock(ctx, int(next.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
					return nil, err
				}
				return f, nil
			}}
			begin := time.Now()
			var last time.Time
			if tc.wait != 0 {
				last = begin.Add(tc.wait)
			}
			got, err := s.claimBefore(ctx, "computer", last)
			var failure *delivery.Failure
			if tc.code == "" && (err != nil || got != ProfileClaim(f)) || tc.code != "" && (got != nil || !errors.As(err, &failure) || failure.Code != tc.code) {
				t.Fatal(got, err)
			}
			if (tc.claims != 0 || tc.wait < 0) && claims != tc.claims || f.closed != tc.closed || time.Since(begin) > 4*time.Second {
				t.Fatal("claims", claims, time.Since(begin))
			}
		})
	}
}

// Inspect runs under both transfer gates. A replaced lifetime at its return
// must refuse the start without reentering either gate or accepting a replay.
func TestInitiatorLosesProfileDuringInspection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, _ := localFixture(t)
	f := &lifetimeFixture{}
	s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return f, nil }}
	process := NewOwnedProcess(nil)
	inspections := 0
	err := s.hold(ctx, p, "computer", func(context.Context) error { return nil }, unprepared, func(active context.Context, o *LocalOwners) error {
		id, err := o.LeaseIdentity(active)
		if err != nil {
			t.Fatal(err)
		}
		send := func() error {
			return o.Sender(process).Exchange(active, []byte("request"), id, release.Build{},
				func(inside context.Context) error {
					inspections++
					if err := o.CheckProfile(inside); err != nil {
						t.Fatal(err)
					}
					f.changed = true
					return nil
				},
				func(context.Context, release.HelperSelfIdentity) error { t.Fatal("request"); return nil },
				func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) {
					t.Fatal("ack")
					return nil, nil
				})
		}
		if send() == nil || !f.changed {
			t.Fatal("accepted changed owner")
		}
		f.changed = false
		return send()
	})
	if err == nil || ctx.Err() != nil || process.state.attempted.Load() || inspections != 1 || f.closed != 1 {
		t.Fatalf("err=%v inspection=%d close=%d", err, inspections, f.closed)
	}
}

// Real pipes and locks with a symbolic child. Its ACK stays open after
// consuming the request. Exchange deliberately uses an independent context.
func TestInitiatorCancelsIndependentExchange(t *testing.T) {
	local, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	caller, done := context.WithTimeout(t.Context(), 5*time.Second)
	defer done()
	p, _ := localFixture(t)
	f := &lifetimeFixture{}
	s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return f, nil }}
	dup := func(file *os.File) *os.File {
		fd, err := unix.FcntlInt(file.Fd(), unix.F_DUPFD_CLOEXEC, 3)
		if err != nil {
			t.Fatal(err)
		}
		copy := os.NewFile(uintptr(fd), "child")
		t.Cleanup(func() { _ = copy.Close() })
		return copy
	}
	var continuation *os.File
	read := make(chan error, 1)
	starts, confirms := 0, 0
	err := s.hold(local, p, "computer", func(context.Context) error { return nil }, unprepared, func(ctx context.Context, o *LocalOwners) error {
		id, err := o.LeaseIdentity(ctx)
		if err != nil {
			t.Fatal(err)
		}
		x := localExchange{owners: o, start: func(active context.Context, _ release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
			starts++
			request := dup(files[0])
			_ = dup(files[1]) // held open until test cleanup
			continuation = dup(files[3])
			go func() {
				b, e := io.ReadAll(request)
				if e == nil && string(b) != "request" {
					e = errors.New("missing request")
				}
				cancel()
				read <- e
			}()
			return release.HelperSelfIdentity{PID: 42, ProcessStart: "fixture"}, nil
		}}
		send := func() error {
			return x.Exchange(caller, []byte("request"), id, release.Build{},
				func(context.Context) error { return nil },
				func(context.Context, release.HelperSelfIdentity) error { return nil },
				func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) {
					confirms++
					return []byte("continue"), nil
				})
		}
		begin := time.Now()
		err = send()
		if err == nil || time.Since(begin) > 2*time.Second || caller.Err() != nil || send() == nil {
			t.Fatalf("missed cancellation or replayed: %v, elapsed %s", err, time.Since(begin))
		}
		return err
	})
	var unknown interface{ Uncertain() bool }
	if !errors.As(err, &unknown) || !unknown.Uncertain() || starts != 1 || confirms != 0 || f.closed != 1 {
		t.Fatalf("err=%v starts=%d confirms=%d closes=%d", err, starts, confirms, f.closed)
	}
	select {
	case e := <-read:
		if e != nil {
			t.Fatal(e)
		}
	case <-caller.Done():
		t.Fatal("request never closed")
	}
	if b, e := io.ReadAll(continuation); e != nil || len(b) != 0 {
		t.Fatal("continued after cancellation", e)
	}
}

type drainFixture struct {
	check, close func() error
	closed       int
}

func (d *drainFixture) MutationDirectory(context.Context) (*os.File, error) {
	return nil, os.ErrInvalid
}
func (d *drainFixture) Duplicate() (*os.File, error) { return nil, errors.New("no lifetime file") }
func (d *drainFixture) Check(context.Context) error {
	if d.closed != 0 {
		return errors.New("drain ended")
	}
	if d.check != nil {
		return d.check()
	}
	return nil
}
func (d *drainFixture) Close() error {
	d.closed++
	if d.close != nil {
		return d.close()
	}
	return nil
}

func TestLocalDrainHeldInsideAllOwners(t *testing.T) {
	for _, mode := range []string{"normal", "other state", "lost lifetime", "busy", "lost admission", "close failed"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			p, state := localFixture(t)
			f := &lifetimeFixture{}
			blocked := errors.New("drain failed")
			checks, takes, admissions := 0, 0, 0
			changed := false
			held := &drainFixture{check: func() error {
				checks++
				if changed {
					return blocked
				}
				return nil
			}, close: func() error {
				if f.closed != 0 {
					t.Fatal("lifetime released before drain")
				}
				until, _ := ctx.Deadline()
				if slot, err := lock.AcquireSlot(ctx, lock.Directory{File: p.Applications, Identity: lock.Identity(p.ApplicationsIdentity)}, until); err == nil {
					slot.Close()
					t.Fatal("slot released before drain")
				}
				if mode == "close failed" {
					return blocked
				}
				return nil
			}}
			i := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return f, nil }, drain: func(active context.Context, path string, current func() error) (ComputerDrain, error) {
				takes++
				if active != ctx || path != state {
					t.Fatal("wrong drain inputs")
				}
				if mode == "lost lifetime" {
					f.changed = true
				}
				if err := current(); err != nil {
					return nil, err
				}
				if mode == "busy" {
					return nil, blocked
				}
				return held, nil
			}}
			err := i.hold(ctx, p, "computer", func(context.Context) error { return nil }, unprepared, func(ctx context.Context, o *LocalOwners) error {
				o.local.state = p.State
				name := state
				if mode == "other state" {
					name = t.TempDir()
				}
				if err := i.exclude(ctx, o, name); err != nil {
					return err
				}
				admissions++
				if held.closed != 0 || checks == 0 {
					t.Fatal("unchecked drain")
				}
				if mode == "lost admission" {
					changed = true
					if o.CheckProfile(ctx) == nil {
						t.Fatal("accepted changed drain")
					}
				}
				return nil
			})
			wantTakes, wantAdmissions := 1, 1
			if mode == "other state" {
				wantTakes = 0
			}
			if mode == "other state" || mode == "lost lifetime" || mode == "busy" {
				wantAdmissions = 0
			}
			if (err == nil) != (mode == "normal") || admissions != wantAdmissions || takes != wantTakes || held.closed != wantAdmissions || f.closed != 1 {
				t.Fatal(err, takes, admissions, held.closed, f.closed)
			}
		})
	}
}

// A transferred helper remains the owner even when the caller can no longer
// accept its result. The symbolic protocol uses real pipes and a real child.
func TestLocalOwnersJoinRetainedChildBeforeRelease(t *testing.T) {
	for _, mode := range []string{"cancel after continue", "final drain check"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			p, _ := localFixture(t)
			child, identity, gate := childExitFixture(t, "gate")
			claim := &lifetimeFixture{}
			drainClosed := make(chan struct{})
			changed := false
			refused := make(chan struct{}, 1)
			drain := &drainFixture{check: func() error {
				if changed {
					select {
					case refused <- struct{}{}:
					default:
					}
					return errors.New("drain changed")
				}
				return nil
			}, close: func() error {
				select {
				case <-child.state.done:
				default:
					t.Error("released before the original Wait completed")
				}
				close(drainClosed)
				return nil
			}}
			i := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return claim, nil }}
			transferred := make(chan error, 1)
			done := make(chan error, 1)
			frames := make(chan string, 1)
			go func() {
				done <- i.hold(ctx, p, "computer", func(context.Context) error { return nil }, unprepared, func(active context.Context, o *LocalOwners) error {
					o.local.drain = drain
					id, err := o.LeaseIdentity(active)
					if err != nil {
						return err
					}
					process := NewOwnedProcess(nil)
					x := o.Sender(process).(localExchange)
					starts := 0
					x.start = func(_ context.Context, _ release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
						starts++
						process.state.attempted.Store(true)
						process.state.launched = true
						process.state.exit = child
						close(process.state.started)
						copies := make([]*os.File, 0, 3)
						for _, index := range []int{0, 1, 3} {
							fd, e := unix.FcntlInt(files[index].Fd(), unix.F_DUPFD_CLOEXEC, 3)
							if e != nil {
								for _, copy := range copies {
									_ = copy.Close()
								}
								return release.HelperSelfIdentity{}, e
							}
							copies = append(copies, os.NewFile(uintptr(fd), "symbolic child"))
						}
						go func() {
							defer copies[0].Close()
							defer copies[1].Close()
							defer copies[2].Close()
							request, e := io.ReadAll(copies[0])
							if e != nil || string(request) != "request" {
								frames <- "bad request"
								return
							}
							_, _ = copies[1].Write([]byte("ack"))
							_ = copies[1].Close()
							frame, e := io.ReadAll(copies[2])
							if e != nil {
								frames <- "read error"
								return
							}
							frames <- string(frame)
						}()
						return identity, nil
					}
					send := func() error {
						return x.Exchange(active, []byte("request"), id, release.Build{}, func(context.Context) error { return nil }, func(context.Context, release.HelperSelfIdentity) error { return nil }, func(_ context.Context, _ release.HelperSelfIdentity, ack []byte) ([]byte, error) {
							if string(ack) != "ack" {
								return nil, errors.New("bad ack")
							}
							return []byte("continue"), nil
						})
					}
					err = send()
					if err == nil && (send() == nil || starts != 1) {
						err = errors.New("replayed exchange")
					}
					if mode == "cancel after continue" {
						cancel()
					} else {
						changed = true
					}
					transferred <- err
					return err
				})
			}()
			timeout := time.After(7 * time.Second)
			select {
			case err := <-transferred:
				if err != nil {
					t.Fatal("exchange", err)
				}
			case err := <-done:
				t.Fatal("returned before transfer", err)
			case <-timeout:
				t.Fatal("no transfer")
			}
			select {
			case frame := <-frames:
				if frame != "continue" {
					t.Fatal("continuation", frame)
				}
			case <-timeout:
				t.Fatal("no continuation")
			}
			if mode == "final drain check" {
				select {
				case <-refused:
				case <-timeout:
					t.Fatal("final drain check was skipped")
				}
			}
			select {
			case <-drainClosed:
				t.Fatal("drain released while child alive")
			case err := <-done:
				t.Fatal("owners released while child alive", err)
			default:
			}
			if _, err := gate.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				var unknown interface{ Uncertain() bool }
				if !errors.As(err, &unknown) || !unknown.Uncertain() || claim.closed != 1 || drain.closed != 1 {
					t.Fatal("cleanup", err, claim.closed, drain.closed)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("child was not joined")
			}
		})
	}
}

// Model the point after both the sender and the helper have closed their
// ends. A second profile must still be excluded during final verification.
func TestInitiatorRetainsBothLeasesThroughFinalChecks(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	until, _ := ctx.Deadline()
	p, _ := localFixture(t)
	slot := lock.Directory{File: p.Applications, Identity: lock.Identity(p.ApplicationsIdentity)}
	state := lock.Directory{File: p.State, Identity: lock.Identity(p.StateIdentity)}
	s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return &lifetimeFixture{}, nil }}
	var borrower *LocalOwners
	checkBusy := func() {
		t.Helper()
		desktop, err := lock.AcquirePromotion(ctx, state, until)
		if desktop != nil {
			_ = desktop.Close()
			t.Fatal("a desktop start was admitted before verification ended")
		}
		var held *lock.Failure
		if !errors.As(err, &held) || held.Code != "owner_lease_held" {
			t.Fatal("failed to measure the start's exclusion", err)
		}
		other, err := lock.AcquireSlot(ctx, slot, until)
		if other != nil {
			_ = other.Close()
			t.Fatal("second profile entered before verification ended")
		}
		if err == nil || ctx.Err() != nil {
			t.Fatal("failed to measure exclusion", err, ctx.Err())
		}
	}
	err := s.hold(ctx, p, "computer", func(context.Context) error { return nil }, unprepared, func(ctx context.Context, o *LocalOwners) error {
		borrower = o
		if err := errors.Join(o.local.slot.Close(), o.local.promotion.Close()); err != nil {
			return err
		}
		o.local.spent, o.local.transferred = true, true
		o.local.drain = &drainFixture{check: func() error { checkBusy(); return nil }, close: func() error { checkBusy(); return nil }}
		checkBusy()
		return o.CheckProfile(ctx)
	})
	if err != nil || borrower == nil || borrower.CheckProfile(ctx) == nil {
		t.Fatal("incorrect owner lifetime", err)
	}
	other, err := lock.AcquireSlot(ctx, slot, until)
	if err != nil {
		t.Fatal(err)
	}
	desktop, err := lock.AcquirePromotion(ctx, state, until)
	if err != nil {
		t.Fatal("the leases were kept after the command", err)
	}
	if err := errors.Join(other.Close(), desktop.Close()); err != nil {
		t.Fatal(err)
	}
}

// A claim that was made under the leases ends after the child and before them.
func TestInitiatorReleasesAnEnclosedClaimAfterTheChild(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, _ := localFixture(t)
	child, _, gate := childExitFixture(t, "gate")
	claim := &lifetimeFixture{}
	s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return claim, nil }}
	released, closed := 0, make(chan struct{})
	var late *LocalOwners
	done := make(chan error, 1)
	left := errors.New("the command gave up")
	go func() {
		done <- s.hold(ctx, p, "computer", func(context.Context) error { return nil }, unprepared, func(ctx context.Context, o *LocalOwners) error {
			late = o
			o.local.drain = &drainFixture{check: func() error { return nil }, close: func() error {
				if released != 1 {
					t.Error("the drain ended before the enclosed claim")
				}
				return nil
			}}
			if o.Enclose(ctx, nil) == nil {
				t.Error("nothing was enclosed")
			}
			if err := o.Enclose(ctx, func() {
				select {
				case <-child.state.done:
				default:
					t.Error("released while the child was alive")
				}
				released++
				close(closed)
			}); err != nil {
				return err
			}
			if o.Enclose(ctx, func() {}) == nil {
				t.Error("a second claim was enclosed")
			}
			process := NewOwnedProcess(nil)
			process.state.attempted.Store(true)
			process.state.launched = true
			process.state.exit = child
			close(process.state.started)
			o.local.process = process
			return left
		})
	}()
	select {
	case <-closed:
		t.Fatal("released before the child ended")
	case err := <-done:
		t.Fatal("returned before the child ended", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := gate.Write([]byte{1}); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, left) || released != 1 || claim.closed != 1 {
		t.Fatal("cleanup", err, released, claim.closed)
	}
	if late.Enclose(ctx, func() {}) == nil {
		t.Fatal("a claim was enclosed by an owner that ended")
	}
}
