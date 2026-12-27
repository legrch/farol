package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/handoff"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"golang.org/x/sys/unix"
)

// Synthetic process observations, not native liveness evidence.
type closureProbe struct {
	result           client.ProcessObservation
	observed, joined int
	joining, release chan struct{}
	until            time.Time
	err, cleanup     error
}

func (p *closureProbe) Observe(_ context.Context, until time.Time) (client.ProcessObservation, error) {
	p.observed++
	if until != p.until {
		return client.ProcessObservation{}, errors.New("renewed deadline")
	}
	return p.result, p.err
}

func (p *closureProbe) Join() error {
	p.joined++
	if p.joining != nil {
		close(p.joining)
		<-p.release
	}
	return p.cleanup
}
func (p *closureProbe) Absent() bool { panic("not evidence") }

func TestObserveOfflineBindsTransferredChild(t *testing.T) {
	for _, fault := range []string{"none", "foreign", "reused", "missing", "unknown", "timeout", "join", "marker", "profile", "alive after exit", "malformed absence", "incomplete exchange", "invalid PID"} {
		t.Run(fault, func(t *testing.T) {
			ctx := t.Context()
			child := release.HelperSelfIdentity{PID: 45, ProcessStart: "original"}
			until := time.Now().Add(time.Minute)
			probe := &closureProbe{until: until, result: client.ProcessObservation{Presence: client.ProcessPresent, Start: child.ProcessStart}}
			want := updater.Closure{ProcessGone: true, MarkerAbsent: true, Drained: true}
			var opens, reads, checks int
			v := &observation{helper: watched{until: until, open: func(pid int) (client.UpdaterProbe, error) {
				opens++
				if pid != 45 {
					t.Fatal("wrong process")
				}
				return probe, nil
			}}, closure: func(context.Context, handoff.ProcessObserver) (updater.Closure, error) {
				reads++
				if fault == "marker" && probe.observed > 0 {
					return updater.Closure{}, handoff.ErrRunningMarker
				}
				return want, nil
			}}
			s := &localOwnership{spent: true, exchanging: true, observation: v, checkProfile: func(context.Context) error {
				checks++
				if fault == "profile" && probe.observed > 0 {
					return errors.New("changed profile")
				}
				return nil
			}}
			o := LocalOwners{local: s}
			copy := o
			// Preflight has no helper. The original process becomes mandatory
			// from the first inspection after the durable PID and start records.
			if got, err := o.ObserveOffline(ctx, release.HelperSelfIdentity{}); err != nil || got != want || opens != 0 {
				t.Fatal(got, err)
			}
			s.child = child
			switch fault {
			case "foreign":
				child.PID++
			case "reused":
				probe.result.Start = "replacement"
			case "missing":
				probe.result = client.ProcessObservation{Presence: client.ProcessAbsent}
			case "unknown":
				probe.result = client.ProcessObservation{}
			case "timeout":
				probe.err = context.DeadlineExceeded
			case "join":
				probe.cleanup = errors.New("not joined")
			case "incomplete exchange":
				s.exchanging = false
			case "invalid PID":
				child.PID = 2147483648
				s.child = child
			}
			got, err := o.ObserveOffline(ctx, child)
			if fault == "none" || fault == "alive after exit" || fault == "malformed absence" {
				if err != nil || got != want || opens != 1 {
					t.Fatal(got, err, opens)
				}
				s.transferred, s.exchanging = true, false
				if fault != "alive after exit" {
					probe.result = client.ProcessObservation{Presence: client.ProcessAbsent}
				}
				if fault == "malformed absence" {
					probe.result.Start = child.ProcessStart
				}
				got, err = copy.ObserveOffline(ctx, child)
			}
			_ = v.finish()
			if probe.observed != probe.joined || opens > 1 {
				t.Fatal("lost original probe", opens, probe)
			}
			if fault == "none" {
				if err != nil || got != want || opens != 1 || probe.joined != 2 || reads != 3 || checks != 6 {
					t.Fatal(got, err, opens, probe, reads, checks)
				}
				return
			}
			if err == nil || got != (updater.Closure{}) || !v.failed {
				t.Fatal("accepted", got, err)
			}
			if fault == "join" || fault == "timeout" || fault == "marker" || fault == "profile" {
				if probe.joined != 1 {
					t.Fatal("missing probe cleanup")
				}
			}
			seen := reads + checks + probe.observed
			if _, err = copy.ObserveOffline(ctx, s.child); err == nil || o.CheckProfile(ctx) == nil || seen != reads+checks+probe.observed {
				t.Fatal("observation resumed")
			}
		})
	}
}

func TestObserveOfflineFailureStopsLocalOwner(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, _ := localFixture(t)
	f := &lifetimeFixture{}
	s := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return f, nil }}
	entered := false
	err := s.hold(ctx, p, "computer", func(context.Context) error { return nil }, func(ctx context.Context, o *LocalOwners) error {
		entered = true
		o.local.observation = &observation{closure: func(context.Context, handoff.ProcessObserver) (updater.Closure, error) {
			return updater.Closure{}, handoff.ErrQuitChanged
		}}
		if _, err := o.ObserveOffline(ctx, release.HelperSelfIdentity{}); err == nil {
			t.Fatal("accepted changed receipt")
		}
		if _, err := o.LeaseIdentity(ctx); err == nil {
			t.Fatal("continued after losing proof")
		}
		return nil // Even a caller ignoring the error cannot report success.
	})
	if err == nil || !entered || f.closed != 1 {
		t.Fatal(err, entered, f.closed)
	}
}

// A synthetic probe stalls in cleanup, with real profile-side lease and slot
// descriptions. Cancellation must close the original pipes before cleanup ends.
func TestObserveOfflineCancellationWhileJoining(t *testing.T) {
	for _, phase := range []string{"before launch", "before request", "after ACK"} {
		t.Run(phase, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			until, _ := ctx.Deadline()
			p, _ := localFixture(t)
			probe := &closureProbe{until: until, joining: make(chan struct{}), release: make(chan struct{}), result: client.ProcessObservation{Presence: client.ProcessAbsent}}
			unblock := sync.OnceFunc(func() { close(probe.release) })
			defer unblock()
			drainClosed := make(chan struct{})
			drain := &drainFixture{close: func() error { close(drainClosed); return nil }}
			claim := &lifetimeFixture{}
			i := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return claim, nil }}
			done := make(chan error, 1)
			returned := make(chan error, 1)
			var starts int
			var pipes []*os.File
			go func() {
				done <- i.hold(ctx, p, "computer", func(context.Context) error { return nil }, func(ctx context.Context, o *LocalOwners) error {
					id, err := o.LeaseIdentity(ctx)
					if err != nil {
						return err
					}
					v := &observation{desktop: watched{until: until, open: func(int) (client.UpdaterProbe, error) { return probe, nil }}}
					v.closure = func(active context.Context, observer handoff.ProcessObserver) (updater.Closure, error) {
						_, err := observer.Observe(active, 42, "previous")
						return updater.Closure{}, err
					}
					o.local.observation = v
					o.local.drain = drain
					x := localExchange{owners: o, start: func(_ context.Context, _ release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
						starts++
						for _, idx := range []int{0, 3} {
							fd, err := unix.FcntlInt(files[idx].Fd(), unix.F_DUPFD_CLOEXEC, 3)
							if err != nil {
								return release.HelperSelfIdentity{}, err
							}
							file := os.NewFile(uintptr(fd), "reader")
							pipes = append(pipes, file)
							t.Cleanup(func() { _ = file.Close() })
						}
						if phase == "after ACK" {
							fd, err := unix.FcntlInt(files[1].Fd(), unix.F_DUPFD_CLOEXEC, 3)
							if err != nil {
								return release.HelperSelfIdentity{}, err
							}
							writer := os.NewFile(uintptr(fd), "ack")
							go func(reader *os.File) {
								defer writer.Close()
								if b, err := io.ReadAll(reader); err == nil && string(b) == "request" {
									_, _ = writer.Write([]byte("ack"))
								}
							}(pipes[0])
						}
						return release.HelperSelfIdentity{PID: 45, ProcessStart: "child"}, nil
					}}
					inspect := func(active context.Context) error {
						if phase != "before launch" {
							return nil
						}
						_, err := o.ObserveOffline(active, release.HelperSelfIdentity{})
						return err
					}
					before := func(active context.Context, child release.HelperSelfIdentity) error {
						v.helper = watched{until: until, open: func(int) (client.UpdaterProbe, error) {
							return &closureProbe{until: until, result: client.ProcessObservation{Presence: client.ProcessPresent, Start: child.ProcessStart}}, nil
						}}
						if phase == "after ACK" {
							return nil
						}
						_, err := o.ObserveOffline(active, child)
						return err
					}
					send := func() error {
						return x.Exchange(ctx, []byte("request"), id, release.Build{}, inspect, before, func(active context.Context, child release.HelperSelfIdentity, ack []byte) ([]byte, error) {
							if phase != "after ACK" || string(ack) != "ack" {
								return nil, errors.New("unexpected acknowledgement")
							}
							if _, err := o.ObserveOffline(active, child); err != nil {
								return nil, err
							}
							return []byte("continue"), nil
						})
					}
					err = send()
					if send() == nil {
						t.Error("replayed")
					}
					returned <- err
					return err
				})
			}()
			select {
			case <-probe.joining:
			case err := <-done:
				t.Fatal("never joined", err)
			case <-ctx.Done():
				t.Fatal("missing probe")
			}
			cancel()
			select {
			case err := <-returned:
				if err == nil {
					t.Fatal("accepted after cancellation")
				}
			case <-time.After(time.Second):
				unblock()
				<-done
				t.Fatal("blocked exchange on probe cleanup")
			}
			if phase == "before launch" && starts != 0 || phase != "before launch" && (starts != 1 || len(pipes) != 2) {
				t.Fatal("unexpected starts", starts)
			}
			for _, r := range pipes {
				if b, err := io.ReadAll(r); err != nil || len(b) != 0 {
					t.Fatal("pipe not closed empty", err)
				}
			}
			if other, err := lock.AcquireSlot(t.Context(), lock.Directory{File: p.Applications, Identity: lock.Identity(p.ApplicationsIdentity)}, until); err == nil {
				_ = other.Close()
				t.Fatal("slot released before join")
			}
			if other, err := lock.AcquirePromotion(t.Context(), lock.Directory{File: p.State, Identity: lock.Identity(p.StateIdentity)}, until); err == nil {
				_ = other.Close()
				t.Fatal("promotion released before join")
			}
			select {
			case <-drainClosed:
				t.Fatal("released Computer drain during join")
			case <-done:
				t.Fatal("released owners during join")
			default:
			}
			unblock()
			if err := <-done; err == nil || claim.closed != 1 || drain.closed != 1 || probe.joined != 1 || probe.observed != 1 {
				t.Fatal("cleanup did not preserve refusal", err, claim.closed, probe)
			}
		})
	}
}

func TestLocalOfflineObservationsUseHeldScope(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	p, _ := localFixture(t)
	f := &lifetimeFixture{}
	i := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return f, nil }}
	err := i.hold(ctx, p, "computer", func(context.Context) error { return nil }, func(ctx context.Context, o *LocalOwners) error {
		// The production parent walk selects these two names. Real locks are
		// on private fixture folders, and the task journal is absent.
		o.local.root, o.local.slotPath, o.local.state = "profile/installed-updates", "Applications/Farol.app", p.State
		if _, err := o.OfflineOwnership(ctx, "other", o.local.slotPath); err == nil {
			t.Fatal("other profile")
		}
		if _, err := o.OfflineOwnership(ctx, o.local.root, "other"); err == nil {
			t.Fatal("other slot")
		}
		if _, err := o.SavedWork(ctx, o.local.root); err == nil {
			t.Fatal("missing readers")
		}
		if _, err := o.OfflineOwnership(ctx, o.local.root, o.local.slotPath); err == nil {
			t.Fatal("unfenced work")
		}
		o.local.drain = &drainFixture{}
		o.local.readers = handoff.WorkReaders{
			Settings: func([]byte) (*int64, error) { t.Fatal("unexpected settings"); return nil, nil },
			Tasks:    func([]byte) (bool, error) { t.Fatal("unexpected tasks"); return false, nil },
			Journal:  func([]byte, string, bool) (bool, error) { t.Fatal("unexpected journal"); return false, nil },
		}
		if _, err := o.SavedWork(ctx, "other"); err == nil {
			t.Fatal("another profile's work")
		}
		if expiry, err := o.SavedWork(ctx, o.local.root); err != nil || expiry != nil {
			t.Fatal("empty held profile", expiry, err)
		}
		held, err := o.OfflineOwnership(ctx, o.local.root, o.local.slotPath)
		if err != nil || !held.ProfileHeld || !held.PromotionHeld || !held.SlotHeld || held.Engine != updater.EngineAbsent || held.PreviousWriterGone || held.PreviousHelperGone {
			t.Fatal("ownership", held, err)
		}
		if n, ts, err := o.LegacyTasks(ctx); err != nil || n != 0 || ts != 0 {
			t.Fatal(n, ts, err)
		}
		f.changed = true
		if _, err := o.OfflineOwnership(ctx, o.local.root, o.local.slotPath); err == nil {
			t.Fatal("changed profile")
		}
		if _, err := o.SavedWork(ctx, o.local.root); err == nil {
			t.Fatal("checked work after losing ownership")
		}
		if _, _, err := o.LegacyTasks(ctx); err == nil {
			t.Fatal("read after losing ownership")
		}
		return nil
	})
	if err == nil || f.closed != 1 || !f.changed {
		t.Fatal(err, f)
	}
}
