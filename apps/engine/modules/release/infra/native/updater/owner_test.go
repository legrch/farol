package updater

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
	"golang.org/x/sys/unix"
)

func TestTransferredAdmissionNeverFallsBack(t *testing.T) {
	parent, identity := borrowedState(t, t.TempDir())
	files := route.Files{Applications: parent, ApplicationsIdentity: identity}
	directory := lock.Directory{File: parent, Identity: lock.Identity(identity)}
	ctx, until := t.Context(), time.Now().Add(time.Minute)
	verify := func(context.Context) error { return nil }
	take := func(a *closedAdmission, f *os.File) error {
		return takeSlot(ctx, files, until, &a.slotAttempted, &a.slotFailed, &a.slotOwner, verify, f)
	}
	rejected := &closedAdmission{}
	if err := take(rejected, parent); err == nil || rejected.slotOwner != nil {
		t.Fatal("acquired instead of inheriting")
	}
	original, err := lock.AcquireSlot(ctx, directory, until)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	accepted := &closedAdmission{}
	if err = original.StartWithSlot(ctx, func(f *os.File, _ lock.Identity) error {
		if take(rejected, f) == nil {
			t.Fatal("retried refused inheritance")
		}
		return take(accepted, f)
	}); err != nil {
		t.Fatal(err)
	}
	if err = original.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := lock.AcquireSlot(ctx, directory, until); err == nil || other != nil {
		t.Fatal("lost custody after sender closed")
	}
	if err = accepted.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := lock.AcquireSlot(ctx, directory, until)
	if err != nil {
		t.Fatal(err)
	}
	if err = other.Close(); err != nil {
		t.Fatal(err)
	}
}

type heldFixture struct{ file *os.File }

func (h heldFixture) Duplicate() (*os.File, error) {
	if h.file == nil {
		return nil, errors.New("lost claim")
	}
	fd, err := unix.FcntlInt(h.file.Fd(), unix.F_DUPFD_CLOEXEC, 3)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), "inherited lifetime"), nil
}
func fixtureClaim(t *testing.T, root, name string) heldFixture {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(root, name), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	if err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	return heldFixture{f}
}
func (h heldFixture) excluded(t *testing.T, want bool) {
	t.Helper()
	f, err := os.Open(h.file.Name())
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	err = unix.Flock(int(f.Fd()), unix.LOCK_SH|unix.LOCK_NB)
	if want && !errors.Is(err, unix.EWOULDBLOCK) || !want && err != nil {
		t.Fatalf("exclusion=%v: %v", want, err)
	}
}

func TestProfileLaunchRefusesMissingSecondClaim(t *testing.T) {
	access := fixtureClaim(t, t.TempDir(), "access")
	files := make([]*os.File, 7)
	_, err := startWithProfile(t.Context(), access, heldFixture{}, files, func([]*os.File) (release.HelperSelfIdentity, error) {
		t.Fatal("started without both claims")
		return release.HelperSelfIdentity{}, nil
	})
	if err == nil || files[4] != nil || files[5] != nil {
		t.Fatal("accepted a partial transfer")
	}
	access.excluded(t, true)
	if err := access.file.Close(); err != nil {
		t.Fatal(err)
	}
	access.excluded(t, false)
}

// The isolated child checks the fixed descriptor roles before request I/O.
// Missing, non-file and aliased inputs must never enter the exchange.
func TestInheritedProfileRoles(t *testing.T) {
	const flag = "FAROL_TEST_INHERITED_PROFILE_ROLES"
	if os.Getenv(flag) == "child" {
		if retainProfile() == nil {
			os.Exit(81)
		}
		os.Exit(0)
	}
	root := t.TempDir()
	promotion := fixtureClaim(t, root, "promotion").file
	access := fixtureClaim(t, root, "access").file
	dir, err := os.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	for name, pair := range map[string][2]*os.File{
		"missing": {access, nil}, "alias": {access, access}, "promotion": {promotion, access}, "directory": {access, dir},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestInheritedProfileRoles$")
			cmd.Env = append(os.Environ(), flag+"=child")
			cmd.ExtraFiles = []*os.File{nil, nil, promotion, nil, pair[0], pair[1]}
			if err := cmd.Run(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestOwnedSender uses a disposable reexecuted test process, not an installed helper.
// Its request and continuation reads require EOF, and it keeps all four inherited
// descriptions until the parent has checked exclusion after closing its owners.
func TestOwnedSender(t *testing.T) {
	const flag = "FAROL_TEST_OWNED_SENDER_CHILD"
	if mode := os.Getenv(flag); mode != "" {
		input, channels, held, err := (OwnedCustody{}).TakeClosed()
		if err != nil {
			os.Exit(81)
		}
		defer input.Close()
		defer channels.Close()
		for _, fd := range []int{profileFD, memberFD} {
			flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFD, 0)
			if err != nil || flags&unix.FD_CLOEXEC == 0 {
				os.Exit(90)
			}
		}
		if err = held.Borrow(func() error { return nil }); err != nil {
			os.Exit(82)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		request, err := input.Read(ctx, time.Now().Add(8*time.Second))
		if mode == "before" {
			if err == nil || len(request) != 0 {
				os.Exit(83)
			}
		} else {
			if err != nil || string(request) != "request" {
				os.Exit(84)
			}
			ack := []byte("ack")
			if mode == "bad" {
				ack = []byte("bad")
			}
			if err = channels.Emit(ctx, time.Now().Add(8*time.Second), ack); err != nil {
				os.Exit(85)
			}
			continuation, err := channels.AwaitContinue(ctx, time.Now().Add(8*time.Second))
			if mode == "bad" || mode == "lost" {
				if err == nil || len(continuation) != 0 {
					os.Exit(86)
				}
			} else if err != nil || string(continuation) != "continue" {
				os.Exit(87)
			}
		}
		if _, err = os.Stdout.Write([]byte{1}); err != nil {
			os.Exit(88)
		}
		var release [1]byte
		if _, err = io.ReadFull(os.Stdin, release[:]); err != nil || release[0] != 1 {
			os.Exit(89)
		}
		if os.Getenv("FAROL_TEST_OWNER_EXIT") != "" {
			if _, err := os.Stdout.Write([]byte{2}); err != nil {
				os.Exit(91)
			}
		}
		os.Exit(0)
	}
	for _, mode := range []string{"ok", "before", "bad", "wrong-lease"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			until := time.Now().Add(time.Minute)
			profilePath, slotPath := t.TempDir(), t.TempDir()
			if err := os.Chmod(profilePath, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(slotPath, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(profilePath, "promotion.lease"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			profile, pi := borrowedState(t, profilePath)
			slotDir, si := borrowedState(t, slotPath)
			pdir := lock.Directory{File: profile, Identity: lock.Identity(pi)}
			sdir := lock.Directory{File: slotDir, Identity: lock.Identity(si)}
			promotion, err := lock.AcquirePromotion(ctx, pdir, until)
			if err != nil {
				t.Fatal(err)
			}
			defer promotion.Close()
			slot, err := lock.AcquireSlot(ctx, sdir, until)
			if err != nil {
				t.Fatal(err)
			}
			defer slot.Close()
			var expected release.HelperIdentity
			if err = promotion.WithFile(ctx, func(_ *os.File, id lock.Identity) error {
				expected = release.HelperIdentity{Device: id.Device, Inode: id.Inode}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if mode == "wrong-lease" {
				expected.Inode = "0"
			}
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOwnedSender$")
			cmd.Env = append(os.Environ(), flag+"="+mode)
			in, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			out, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			cmd.Stderr = os.Stderr
			started := false
			defer func() {
				if started {
					cancel()
					_ = cmd.Wait()
				}
			}()
			access := fixtureClaim(t, profilePath, "access")
			members := fixtureClaim(t, profilePath, "members")
			starts, befores, confirms := 0, 0, 0
			var startup context.Context
			sender := OwnedSender{Promotion: promotion, Slot: slot, Start: func(active context.Context, _ release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
				starts++
				startup = active
				return startWithProfile(active, access, members, files, func(inherited []*os.File) (release.HelperSelfIdentity, error) {
					cmd.ExtraFiles = inherited
					if err := cmd.Start(); err != nil {
						return release.HelperSelfIdentity{}, err
					}
					started = true
					return release.HelperSelfIdentity{PID: int64(cmd.Process.Pid), ProcessStart: "fixture"}, nil
				})
			}}
			before := func(_ context.Context, self release.HelperSelfIdentity) error {
				befores++
				if self.PID != int64(cmd.Process.Pid) || self.ProcessStart != "fixture" {
					return errors.New("identity mismatch")
				}
				if mode == "before" {
					return errors.New("refused")
				}
				return nil
			}
			confirm := func(_ context.Context, self release.HelperSelfIdentity, ack []byte) ([]byte, error) {
				confirms++
				if self.PID != int64(cmd.Process.Pid) || self.ProcessStart != "fixture" || string(ack) != "ack" {
					return nil, errors.New("bad acknowledgement")
				}
				return []byte("continue"), nil
			}
			err = sender.Exchange(ctx, []byte("request"), expected, release.Build{}, func(context.Context) error { return nil }, before, confirm)
			if (mode == "ok") != (err == nil) {
				t.Fatalf("mode %s: %v", mode, err)
			}
			wantStarts, wantBefore, wantConfirm := 1, 1, 1
			if mode == "before" {
				wantConfirm = 0
			}
			if mode == "wrong-lease" {
				wantStarts, wantBefore, wantConfirm = 0, 0, 0
			}
			if starts != wantStarts || befores != wantBefore || confirms != wantConfirm {
				t.Fatalf("starts=%d before=%d confirm=%d", starts, befores, confirms)
			}
			if mode != "wrong-lease" {
				if err = errors.Join(access.file.Close(), members.file.Close()); err != nil {
					t.Fatal(err)
				}
				access.excluded(t, true)
				members.excluded(t, true)
				if startup == nil || startup.Err() == nil {
					t.Fatal("expected expired startup context before observing live child")
				}
				if err := promotion.Close(); err != nil {
					t.Fatal(err)
				}
				if err := slot.Close(); err != nil {
					t.Fatal(err)
				}
				if rival, e := lock.AcquirePromotion(ctx, pdir, until); e == nil || rival != nil {
					if rival != nil {
						rival.Close()
					}
					t.Fatal("promotion lock lost")
				}
				if rival, e := lock.AcquireSlot(ctx, sdir, until); e == nil || rival != nil {
					if rival != nil {
						rival.Close()
					}
					t.Fatal("slot lock lost")
				}
				if pipe, ok := out.(*os.File); ok {
					if e := pipe.SetReadDeadline(time.Now().Add(5 * time.Second)); e != nil {
						t.Fatal(e)
					}
				}
				var observed [1]byte
				if _, e := io.ReadFull(out, observed[:]); e != nil || observed[0] != 1 {
					t.Fatalf("child did not observe sealed streams: %v", e)
				}
			}
			if retry := sender.Exchange(ctx, []byte("request"), expected, release.Build{}, func(context.Context) error { return nil }, before, confirm); retry == nil || starts != wantStarts {
				t.Fatalf("unexpected replay: %v, starts=%d", retry, starts)
			}
			if started {
				if _, err := in.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				if err := cmd.Wait(); err != nil {
					t.Fatal(err)
				}
				started = false
				access.excluded(t, false)
				members.excluded(t, false)
			}
		})
	}
}

// TestOwnedSenderSurvivesInitiatorExit uses two disposable test processes. The
// child stands in for a helper; no installed application or update is used.
func TestOwnedSenderSurvivesInitiatorExit(t *testing.T) {
	const flag = "FAROL_TEST_OWNER_EXIT"
	if mode := os.Getenv(flag); mode != "" {
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		until := time.Now().Add(time.Minute)
		profilePath, slotPath := os.Getenv("FAROL_TEST_PROFILE"), os.Getenv("FAROL_TEST_SLOT")
		profile, pi := borrowedState(t, profilePath)
		slotDir, si := borrowedState(t, slotPath)
		promotion, err := lock.AcquirePromotion(ctx, lock.Directory{File: profile, Identity: lock.Identity(pi)}, until)
		if err != nil {
			t.Fatal(err)
		}
		slot, err := lock.AcquireSlot(ctx, lock.Directory{File: slotDir, Identity: lock.Identity(si)}, until)
		if err != nil {
			t.Fatal(err)
		}
		var expected release.HelperIdentity
		if err = promotion.WithFile(ctx, func(_ *os.File, id lock.Identity) error {
			expected = release.HelperIdentity(id)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		access := fixtureClaim(t, profilePath, "access")
		members := fixtureClaim(t, profilePath, "members")
		helper := mode
		if mode == "killed" {
			helper = "ok"
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestOwnedSender$")
		cmd.Env = append(os.Environ(), "FAROL_TEST_OWNED_SENDER_CHILD="+helper)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		sender := OwnedSender{Promotion: promotion, Slot: slot, Start: func(active context.Context, _ release.Build, files []*os.File) (release.HelperSelfIdentity, error) {
			return startWithProfile(active, access, members, files, func(inherited []*os.File) (release.HelperSelfIdentity, error) {
				cmd.ExtraFiles = inherited
				if err := cmd.Start(); err != nil {
					return release.HelperSelfIdentity{}, err
				}
				return release.HelperSelfIdentity{PID: int64(cmd.Process.Pid), ProcessStart: "fixture"}, nil
			})
		}}
		err = sender.Exchange(ctx, []byte("request"), expected, release.Build{}, func(context.Context) error { return nil },
			func(context.Context, release.HelperSelfIdentity) error { return nil },
			func(_ context.Context, _ release.HelperSelfIdentity, ack []byte) ([]byte, error) {
				if string(ack) != "ack" {
					return nil, errors.New("bad acknowledgement")
				}
				if mode == "lost" {
					// Drop all initiator descriptors after ACK, before continue.
					os.Exit(0)
				}
				return []byte("continue"), nil
			})
		if helper != "ok" || err != nil {
			t.Fatalf("exchange: %v", err)
		}
		if mode == "killed" {
			_ = unix.Kill(os.Getpid(), unix.SIGKILL)
			select {}
		}
		// Simulate the initiator disappearing without closing or unlocking owners.
		os.Exit(0)
	}
	for _, mode := range []string{"ok", "lost", "killed"} {
		t.Run(mode, func(t *testing.T) {
			profile, slot := t.TempDir(), t.TempDir()
			if err := errors.Join(os.Chmod(profile, 0700), os.Chmod(slot, 0700)); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(profile, "promotion.lease"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			childInput, gate, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer childInput.Close()
			defer gate.Close()
			output, childOutput, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer output.Close()
			defer childOutput.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOwnedSenderSurvivesInitiatorExit$")
			cmd.Env = append(os.Environ(), flag+"="+mode, "FAROL_TEST_PROFILE="+profile, "FAROL_TEST_SLOT="+slot)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = childInput, childOutput, os.Stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			childInput.Close()
			childOutput.Close()
			err = cmd.Wait()
			if state := cmd.ProcessState.Sys().(syscall.WaitStatus); mode == "killed" && state.Signal() != unix.SIGKILL || mode != "killed" && err != nil {
				t.Fatal(err)
			}
			if err := output.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
				t.Fatal(err)
			}
			var observed [1]byte
			if _, err := io.ReadFull(output, observed[:]); err != nil || observed[0] != 1 {
				t.Fatalf("helper did not reach gate: %v", err)
			}
			paths := []string{filepath.Join(profile, "promotion.lease"), slot, filepath.Join(profile, "access"), filepath.Join(profile, "members")}
			check := func(blocked bool) {
				t.Helper()
				for _, path := range paths {
					f, err := os.Open(path)
					if err != nil {
						t.Fatal(err)
					}
					// Exit can close stdout before the inherited locks.
					until := time.Now().Add(time.Second)
					for {
						err = unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
						if blocked || !errors.Is(err, unix.EWOULDBLOCK) || !time.Now().Before(until) {
							break
						}
						time.Sleep(5 * time.Millisecond)
					}
					_ = f.Close()
					if blocked && !errors.Is(err, unix.EWOULDBLOCK) || !blocked && err != nil {
						t.Fatalf("lock %s blocked=%t: %v", path, blocked, err)
					}
				}
			}
			check(true)
			if _, err := gate.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
			gate.Close()
			if _, err := io.ReadFull(output, observed[:]); err != nil || observed[0] != 2 {
				t.Fatalf("helper did not consume the release byte: %v", err)
			}
			if _, err := output.Read(observed[:]); !errors.Is(err, io.EOF) {
				t.Fatalf("helper did not exit: %v", err)
			}
			check(false)
		})
	}
}

func TestOwnedSenderBoundsPromotionQueueBySlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	state, slotPath := t.TempDir(), t.TempDir()
	if os.Chmod(state, 0700) != nil || os.Chmod(slotPath, 0700) != nil || os.WriteFile(filepath.Join(state, "promotion.lease"), nil, 0600) != nil {
		t.Fatal("fixture")
	}
	profile, pi := borrowedState(t, state)
	app, ai := borrowedState(t, slotPath)
	p, err := lock.AcquirePromotion(ctx, lock.Directory{File: profile, Identity: lock.Identity(pi)}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	busy := make(chan lock.Identity, 1)
	releaseGate := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- p.WithFile(ctx, func(_ *os.File, id lock.Identity) error {
			busy <- id
			select {
			case <-releaseGate:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	defer func() {
		close(releaseGate)
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	var expected lock.Identity
	select {
	case expected = <-busy:
	case <-ctx.Done():
		t.Fatal("promotion gate not acquired")
	}
	until := time.Now().Add(150 * time.Millisecond)
	slot, err := lock.AcquireSlot(ctx, lock.Directory{File: app, Identity: lock.Identity(ai)}, until)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	sender := OwnedSender{Promotion: p, Slot: slot, Start: func(context.Context, release.Build, []*os.File) (release.HelperSelfIdentity, error) {
		t.Fatal("started")
		return release.HelperSelfIdentity{}, nil
	}}
	err = sender.Exchange(ctx, []byte("request"), release.HelperIdentity(expected), release.Build{}, func(context.Context) error { t.Fatal("inspected before gate"); return nil }, func(context.Context, release.HelperSelfIdentity) error { return nil }, func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) { return nil, nil })
	if err == nil || time.Now().Before(until) || time.Since(until) > time.Second || ctx.Err() != nil {
		t.Fatal("missed slot deadline", err)
	}
}

func TestOwnedSenderBoundsFirstInspectionBySlot(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	state, slotPath := t.TempDir(), t.TempDir()
	if os.Chmod(state, 0700) != nil || os.Chmod(slotPath, 0700) != nil || os.WriteFile(filepath.Join(state, "promotion.lease"), nil, 0600) != nil {
		t.Fatal("fixture")
	}
	profile, pi := borrowedState(t, state)
	app, ai := borrowedState(t, slotPath)
	p, err := lock.AcquirePromotion(ctx, lock.Directory{File: profile, Identity: lock.Identity(pi)}, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var expected lock.Identity
	if err := p.WithFile(ctx, func(_ *os.File, id lock.Identity) error { expected = id; return nil }); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(200 * time.Millisecond)
	slot, err := lock.AcquireSlot(ctx, lock.Directory{File: app, Identity: lock.Identity(ai)}, until)
	if err != nil {
		t.Fatal(err)
	}
	defer slot.Close()
	sender := OwnedSender{Promotion: p, Slot: slot, Start: func(context.Context, release.Build, []*os.File) (release.HelperSelfIdentity, error) {
		t.Fatal("launched after inspection timed out")
		return release.HelperSelfIdentity{}, nil
	}}
	observations := 0
	inspect := func(active context.Context) error {
		observations++
		if deadline, ok := active.Deadline(); !ok || !deadline.Equal(until) {
			t.Fatalf("inspection deadline %v, want %v", deadline, until)
		}
		<-active.Done()
		return active.Err()
	}
	err = sender.Exchange(ctx, []byte("request"), release.HelperIdentity(expected), release.Build{}, inspect,
		func(context.Context, release.HelperSelfIdentity) error { t.Fatal("recorded PID"); return nil },
		func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) {
			t.Fatal("sent continuation")
			return nil, nil
		})
	if err == nil || observations != 1 || time.Now().Before(until) || time.Since(until) > time.Second || ctx.Err() != nil {
		t.Fatalf("unbounded inspection %d: %v", observations, err)
	}
}

// TestChildExitProcess is a disposable copy of the test executable. The gate
// is owned by the test and lets it observe timeout before allowing child exit.
func TestChildExitProcess(t *testing.T) {
	mode := os.Getenv("FAROL_TEST_CHILD_EXIT")
	if mode == "" {
		return
	}
	switch mode {
	case "ok":
		_, _ = os.Stdout.Write([]byte("exact output\x00\n"))
	case "diagnostics":
		_, _ = os.Stderr.WriteString("{\"phase\": \"verified\", \"operationId\": \"00000000000000000000000000000000\"}\n")
	case "long":
		_, _ = os.Stdout.Write(make([]byte, 4097))
	case "nonzero":
		os.Exit(17)
	case "gate":
		var b [1]byte
		if _, err := io.ReadFull(os.Stdin, b[:]); err != nil || b[0] != 1 {
			os.Exit(19)
		}
	default:
		os.Exit(20)
	}
	os.Exit(0)
}

func childExitFixture(t *testing.T, mode string) (*ChildExit, release.HelperSelfIdentity, io.WriteCloser) {
	t.Helper()
	holder := NewChildExit()
	cmd := exec.Command(os.Args[0], "-test.run=^TestChildExitProcess$")
	cmd.Env = append(os.Environ(), "FAROL_TEST_CHILD_EXIT="+mode)
	cmd.Stdout = holder.Output()
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		t.Fatal(err)
	}
	identity := release.HelperSelfIdentity{PID: int64(cmd.Process.Pid), ProcessStart: "symbolic birth"}
	t.Cleanup(func() {
		_ = in.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := holder.Join(ctx); err != nil {
			t.Errorf("join child: %v", err)
		}
	})
	if err := holder.Retain(cmd, identity); err != nil {
		t.Fatal(err)
	}
	return holder, identity, in
}

func TestChildExitResultAndReplay(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		wantErr bool
	}{{"ok", false}, {"long", true}} {
		t.Run(tc.mode, func(t *testing.T) {
			holder, identity, _ := childExitFixture(t, tc.mode)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			got, err := holder.WaitClosed(ctx, identity)
			if (err != nil) != tc.wantErr {
				t.Fatalf("WaitClosed: %+v, %v", got, err)
			}
			if !tc.wantErr && (got.Helper != identity || got.Code == nil || *got.Code != 0 || got.Signal != "" || string(got.Output) != "exact output\x00\n") {
				t.Fatalf("unexpected result: %+v", got)
			}
			copy := *holder
			if _, err := copy.WaitClosed(ctx, identity); err == nil {
				t.Fatal("replay through copy succeeded")
			}
		})
	}
}

func TestChildExitNonzero(t *testing.T) {
	holder, identity, _ := childExitFixture(t, "nonzero")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got, err := holder.WaitClosed(ctx, identity)
	if err != nil || got.Helper != identity || got.Code == nil || *got.Code != 17 || got.Signal != "" {
		t.Fatalf("lost nonzero exit: %+v, %v", got, err)
	}
}

func TestChildExitWrongIdentityConsumesAttempt(t *testing.T) {
	holder, identity, _ := childExitFixture(t, "ok")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	wrong := identity
	wrong.ProcessStart = "other birth"
	if _, err := holder.WaitClosed(ctx, wrong); err == nil {
		t.Fatal("accepted wrong identity")
	}
	copy := *holder
	if _, err := copy.WaitClosed(ctx, identity); err == nil {
		t.Fatal("wrong identity permitted replay")
	}
}

func TestChildExitTimeoutStillReaps(t *testing.T) {
	holder, identity, gate := childExitFixture(t, "gate")
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if _, err := holder.WaitClosed(ctx, identity); err == nil {
		t.Fatal("wait succeeded while child held gate")
	}
	if _, err := gate.Write([]byte{1}); err != nil {
		t.Fatalf("child was killed or gate closed: %v", err)
	}
	joinCtx, joinCancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer joinCancel()
	if err := holder.Join(joinCtx); err != nil {
		t.Fatalf("late join: %v", err)
	}
	copy := *holder
	if _, err := copy.WaitClosed(joinCtx, identity); err == nil {
		t.Fatal("timed-out attempt replayed")
	}
}

func TestChildExitInvalidCustodyStillReaps(t *testing.T) {
	for _, which := range []string{"wrong pid", "joined stderr"} {
		t.Run(which, func(t *testing.T) {
			holder := NewChildExit()
			cmd := exec.Command(os.Args[0], "-test.run=^TestChildExitProcess$")
			cmd.Env = append(os.Environ(), "FAROL_TEST_CHILD_EXIT=ok")
			cmd.Stdout = holder.Output()
			if which == "joined stderr" {
				cmd.Stderr = cmd.Stdout
				cmd.Env = append(os.Environ(), "FAROL_TEST_CHILD_EXIT=diagnostics")
			}
			cmd.WaitDelay = time.Second
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			wrong := release.HelperSelfIdentity{PID: int64(cmd.Process.Pid), ProcessStart: "symbolic birth"}
			if which == "wrong pid" {
				wrong.PID++
			}
			if err := holder.Retain(cmd, wrong); err == nil {
				t.Error("accepted invalid child custody")
			}
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			if err := holder.Join(ctx); err != nil {
				t.Fatalf("failed to reap after rejected identity: %v", err)
			}
			if cmd.ProcessState == nil {
				t.Fatal("original child was not reaped")
			}
			if _, err := holder.WaitClosed(ctx, wrong); err == nil {
				t.Fatal("cleanup gave terminal authority")
			}
		})
	}
}

// Inspect the exact argv without executing a package or installed helper.
func TestOwnedCommandHasOneRoleAndFourLocks(t *testing.T) {
	files := []*os.File{new(os.File), new(os.File), new(os.File), new(os.File), new(os.File), new(os.File), new(os.File)}
	want := slices.Clone(files)
	output := NewChildExit().Output()
	path := "/fixture/Farol.app/Contents/Resources/app/farol-backend"
	cmd := ownedCommand(path, files, output)
	files[6] = nil
	if cmd.Path != path || !slices.Equal(cmd.Args, []string{path, "run-owned-release-helper"}) || cmd.Dir != "/" ||
		!slices.Equal(cmd.Env, []string{"LANG=C.UTF-8", "PATH=/usr/bin:/bin"}) || cmd.SysProcAttr == nil || !cmd.SysProcAttr.Setsid ||
		!slices.Equal(cmd.ExtraFiles, want) || cmd.Stdin != nil || cmd.Stdout != output || cmd.Stderr != nil || cmd.WaitDelay <= 0 || cmd.Cancel != nil {
		t.Fatal("command or descriptor map changed")
	}
}

func TestOwnedProcessRefusesAnUnqualifiedStartOnce(t *testing.T) {
	p := NewOwnedProcess(nil)
	other := *p
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	for _, owner := range []*OwnedProcess{p, &other} {
		if got, err := owner.Start(ctx, release.Build{}, nil); err == nil || got != (release.HelperSelfIdentity{}) {
			t.Fatal("unqualified launch")
		}
		if !owner.state.attempted.Load() || owner.state.launched || owner.state.identified {
			t.Fatal("lost start refusal")
		}
		if _, err := owner.WaitClosed(ctx, release.HelperSelfIdentity{}); err == nil {
			t.Fatal("observed nonexistent child")
		}
		if err := owner.Join(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// A disposable reexec held at a test-owned gate. Only the identity probe and
// original process wait are native. No updater or installed app is launched.
func TestOwnedProcessIdentifiesOriginalChild(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("production process identification runs on Darwin")
	}
	for _, cancelled := range []bool{false, true} {
		child := NewOwnedProcess(nil).state
		cmd := exec.Command(os.Args[0], "-test.run=^TestChildExitProcess$")
		cmd.Env = append(os.Environ(), "FAROL_TEST_CHILD_EXIT=gate")
		cmd.WaitDelay = time.Second
		cmd.Stdout = child.exit.Output()
		gate, err := cmd.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(4 * time.Second)
		ctx, cancel := context.WithDeadline(t.Context(), deadline)
		if cancelled {
			cancel()
		}
		if err := cmd.Start(); err != nil {
			cancel()
			gate.Close()
			t.Fatal(err)
		}
		identity, err := child.identify(ctx, deadline, cmd)
		cancel()
		_, writeErr := gate.Write([]byte{1})
		_ = gate.Close()
		joinCtx, done := context.WithTimeout(t.Context(), 4*time.Second)
		if e := child.exit.Join(joinCtx); e != nil {
			done()
			t.Fatal(e)
		}
		done()
		if writeErr != nil || identity.PID != int64(cmd.Process.Pid) || (err != nil) != cancelled || (identity.ProcessStart == "") != cancelled || !cmd.ProcessState.Success() {
			t.Fatalf("measured=%+v err=%v cancelled=%t", identity, err, cancelled)
		}
	}
}

// The child has been reaped. The image measurement reaches the original
// deadline while cancellation delivery lags behind the clock.
func TestOwnedProcessRefusesLateMeasurement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := deadlineContext{context.Background(), time.Now().Add(time.Second)}
		helper := release.HelperSelfIdentity{PID: 123, ProcessStart: "original"}
		p := NewOwnedProcess(nil)
		s := p.state
		s.attempted.Store(true)
		s.launched, s.identified = true, true
		s.exit.state = &childExitState{
			retained: true, reaped: true, done: make(chan struct{}), helper: helper,
			exit: client.ClosedExit{Helper: helper, Code: new(int)},
		}
		close(s.exit.state.done)
		close(s.started)
		calls := 0
		measure := func() error {
			calls++
			time.Sleep(time.Second)
			return nil
		}
		got, err := s.waitClosed(ctx, helper, measure)
		if calls != 1 || ctx.Err() != nil || err == nil || got.Code != nil {
			t.Fatalf("measurement count %d, exit %+v, error %v", calls, got, err)
		}
		if err = p.Join(t.Context()); err != nil {
			t.Fatal(err)
		}
		fresh := deadlineContext{context.Background(), time.Now().Add(time.Second)}
		if _, err = s.waitClosed(fresh, helper, measure); err == nil || calls != 1 {
			t.Fatal("late exit became available again")
		}
	})
}

// A process may already exist when identification fails before the first
// request byte. Model its pending Wait independently of both pipe contexts.
func TestIdentificationFailureKeepsTheOriginalWaiter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		parents, _ := localFixture(t)
		claim, drain := &lifetimeFixture{}, &drainFixture{}
		i := initiatorState{claim: func(context.Context, string) (ProfileClaim, error) { return claim, nil }}
		child := NewOwnedProcess(nil)
		original := child.state
		exit := make(chan struct{})
		original.exit.state = &childExitState{done: exit}
		finished := make(chan error, 1)
		go func() {
			finished <- i.hold(ctx, parents, "computer", func(context.Context) error { return nil }, unprepared, func(ctx context.Context, o *LocalOwners) error {
				o.local.drain = drain
				id, err := o.LeaseIdentity(ctx)
				if err != nil {
					return err
				}
				exchange := o.Sender(child).(localExchange)
				exchange.start = func(context.Context, release.Build, []*os.File) (release.HelperSelfIdentity, error) {
					original.attempted.Store(true)
					original.launched = true
					close(original.started)
					// The caller can no longer identify or wait on its argument.
					*child = *NewOwnedProcess(nil)
					cancel()
					return release.HelperSelfIdentity{}, fail(true)
				}
				return exchange.Exchange(ctx, []byte("request"), id, release.Build{}, func(context.Context) error { return nil },
					func(context.Context, release.HelperSelfIdentity) error { t.Error("request"); return fail(true) },
					func(context.Context, release.HelperSelfIdentity, []byte) ([]byte, error) {
						t.Error("confirmation")
						return nil, fail(true)
					})
			})
		}()
		synctest.Wait()
		if !original.launched || claim.closed != 0 || drain.closed != 0 {
			t.Error("released profile before Wait", original.launched, claim.closed, drain.closed)
		}
		original.exit.state.reaped = true
		close(exit)
		var unknown interface{ Uncertain() bool }
		if err := <-finished; !errors.As(err, &unknown) || !unknown.Uncertain() || claim.closed != 1 || drain.closed != 1 {
			t.Fatal("cleanup changed outcome", err, claim.closed, drain.closed)
		}
	})
}
