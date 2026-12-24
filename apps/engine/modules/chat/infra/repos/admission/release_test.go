//go:build darwin || linux

package admission

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"slices"
	"strconv"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/pkg/clock"
)

// child is the body of the re-executed test binary.
func child(root string) int {
	store, err := New(root, clock.System{})
	if err != nil {
		return 2
	}
	call, step := os.Getenv(childCall), os.Getenv(childStep)
	if call == "race" {
		os.Stdout.WriteString("ready\n")
		if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
			return 2
		}
		for key := range contended {
			os.Stdout.WriteString(string(admit(store, keyOf(strconv.Itoa(key)), intentA)) + "\n")
		}
		return 0
	}
	if call == "paused" {
		// Say so between the stat and the unlink of the sweep, and go on when the
		// parent closes the input.
		unlinkat := store.system.unlinkat
		store.system.unlinkat = func(directory int, name string, flags int) error {
			os.Stdout.WriteString("paused\n")
			if _, err := io.Copy(io.Discard, os.Stdin); err != nil {
				return err
			}
			return unlinkat(directory, name, flags)
		}
		os.Stdout.WriteString(string(admit(store, keyOf("turn-a"), intentA)) + "\n")
		return 0
	}
	intercept(store, step, func() error {
		_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
		select {}
	})
	if call == "admit" {
		admit(store, keyOf("turn-a"), intentA)
	} else {
		release(store, keyOf("turn-a"))
	}
	// The step was never reached.
	return 3
}

func TestReleaseForgetsOneRecordSoThatItIsAdmittedAgain(t *testing.T) {
	root := records(t)
	store := openNow(t, root)
	a, b := keyOf("turn-a"), keyOf("turn-b")
	// Neither a missing directory nor a missing record needs releasing.
	if got := release(store, a); got != repo.TurnReleased {
		t.Fatal(got)
	}
	if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("release created the directory", err)
	}
	if admit(store, a, intentA) != repo.TurnAdmitted || admit(store, b, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	for range 2 {
		if got := release(store, a); got != repo.TurnReleased || onDisk(t, root, a) != "absent" || onDisk(t, root, b) != "complete" {
			t.Fatal(got)
		}
	}
	if got := admit(store, a, intentA); got != repo.TurnAdmitted {
		t.Fatal(got)
	}
}

func TestReleaseRefusesBeforeTouchingAnything(t *testing.T) {
	root := records(t)
	key := keyOf("turn-a")
	store := openNow(t, root)
	if admit(store, key, intentA) != repo.TurnAdmitted {
		t.Fatal("seed")
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if got := store.Release(cancelled, key); got != repo.ReleaseUnavailable {
		t.Fatal(got)
	}
	for _, bad := range []string{"", key[1:], "../" + key[3:]} {
		if got := release(store, bad); got != repo.ReleaseUnavailable {
			t.Fatal(bad, got)
		}
	}
	if onDisk(t, root, key) != "complete" {
		t.Fatal("record removed")
	}
}

// A release that cannot remove what is there removes nothing.
func TestReleaseNeverRemovesADirectory(t *testing.T) {
	root := records(t)
	key := keyOf("turn-a")
	if err := os.MkdirAll(fileOf(root, key), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := release(openNow(t, root), key); got != repo.ReleaseUnavailable {
		t.Fatal(got)
	}
	if _, err := os.Lstat(fileOf(root, key)); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseFaultAtEveryStep(t *testing.T) {
	type fault struct {
		step   string
		answer repo.TurnRelease
		disk   string
		repeat repo.TurnAdmission
	}
	table := []fault{
		{"directoryOpen", repo.ReleaseUnavailable, "complete", repo.TurnReplayed},
		{"unlink", repo.ReleaseUnavailable, "complete", repo.TurnReplayed},
		{"unlink+lookup", repo.ReleaseUnknown, "complete", repo.TurnReplayed},
		{"lock", repo.ReleaseUnavailable, "complete", repo.TurnReplayed},
		{"unlinked", repo.ReleaseUnknown, "absent", repo.TurnAdmitted},
		{"unlinked+lookup", repo.ReleaseUnknown, "absent", repo.TurnAdmitted},
		{"directorySync", repo.ReleaseUnknown, "absent", repo.TurnAdmitted},
		{"directorySynced", repo.ReleaseUnknown, "absent", repo.TurnAdmitted},
	}
	// The directory is opened before the unlink here and after it in TypeScript.
	for _, stated := range shared(t).ReleaseFailures {
		index := slices.IndexFunc(table, func(f fault) bool { return f.step == stated.Step })
		if index < 0 {
			t.Fatal("unhandled step", stated.Step)
		}
		if stated.Step != "directoryOpen" && (table[index].disk != stated.Disk || table[index].repeat != stated.Repeat) {
			t.Fatal("differs from the fixture", stated.Step)
		}
	}
	for _, f := range table {
		t.Run(f.step, func(t *testing.T) {
			root := records(t)
			key := keyOf("turn-a")
			store := openNow(t, root)
			if admit(store, key, intentA) != repo.TurnAdmitted {
				t.Fatal("seed")
			}
			interceptAll(store, f.step)
			if got := release(store, key); got != f.answer {
				t.Fatal("answer", got)
			}
			if got := onDisk(t, root, key); got != f.disk {
				t.Fatal("disk", got)
			}
			if got := admit(openNow(t, root), key, intentA); got != f.repeat {
				t.Fatal("repeat", got)
			}
		})
	}
}

// Only a directory that is missing at the first lookup holds no record. One that
// disappears before it is opened may still hold it elsewhere.
func TestDirectoryLostBeforeItsOpenIsUnavailable(t *testing.T) {
	for _, call := range []string{"admit", "release"} {
		t.Run(call, func(t *testing.T) {
			root := records(t)
			key := keyOf("turn-a")
			if admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
				t.Fatal("seed")
			}
			store := openNow(t, root)
			intercept(store, "directoryOpen", func() error { return os.Rename(root, root+".moved") })
			got, want := "", "unavailable"
			if call == "admit" {
				got = string(admit(store, key, intentA))
			} else {
				got = string(release(store, key))
			}
			if got != want || onDisk(t, root+".moved", key) != "complete" {
				t.Fatal(got)
			}
		})
	}
}

// An absent record is only released once its directory is synced.
func TestReleaseOfAnAbsentRecordNeedsTheSync(t *testing.T) {
	root := records(t)
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	store := openNow(t, root)
	intercept(store, "directorySync", failing)
	if got := release(store, keyOf("turn-a")); got != repo.ReleaseUnknown {
		t.Fatal(got)
	}
}

func TestReleaseProcessKilledAtEveryStep(t *testing.T) {
	for _, c := range []struct {
		step, disk string
		repeat     repo.TurnAdmission
	}{
		{"directoryOpen", "complete", repo.TurnReplayed},
		{"unlink", "complete", repo.TurnReplayed},
		{"unlinked", "absent", repo.TurnAdmitted},
		{"directorySync", "absent", repo.TurnAdmitted},
		{"directorySynced", "absent", repo.TurnAdmitted},
	} {
		t.Run(c.step, func(t *testing.T) {
			root := records(t)
			key := keyOf("turn-a")
			if admit(openNow(t, root), key, intentA) != repo.TurnAdmitted {
				t.Fatal("seed")
			}
			kill(t, root, "release", c.step)
			if got := onDisk(t, root, key); got != c.disk {
				t.Fatal("disk", got)
			}
			if got := admit(openNow(t, root), key, intentA); got != c.repeat {
				t.Fatal("repeat", got)
			}
		})
	}
}
