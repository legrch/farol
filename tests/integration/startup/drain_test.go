//go:build darwin || linux

package startup_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

func releaseDrainFixture(t *testing.T) (string, string) {
	t.Helper()
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return state, makeDrainFixture(t, state)
}

func makeDrainFixture(t *testing.T, state string) string {
	t.Helper()
	root := filepath.Join(state, "secure-mcp-connector", "computer-authority")
	dir := filepath.Join(root, "mcp-lifecycle")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lifetime.lock"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "stopping"), 0700); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(root, "execution-fence-mutation.lock")
}

// Publish the receipt as one name only once all its bytes are present.
func publishDrainFile(path, contents string) error {
	if err := os.WriteFile(path+".pending", []byte(contents), 0600); err != nil {
		return err
	}
	return os.Rename(path+".pending", path)
}

func waitDrainFile(path string) error {
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
	return errors.New("timed out waiting for fixture receipt")
}

func assertLifetimeAvailable(t *testing.T, state string, want bool) {
	t.Helper()
	file, err := os.OpenFile(filepath.Join(state, "secure-mcp-connector", "computer-authority", "mcp-lifecycle", "lifetime.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	err = unix.Flock(int(file.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if want && err != nil {
		t.Fatalf("released lifetime still locked: %v", err)
	}
	if !want && !errors.Is(err, unix.EWOULDBLOCK) && !errors.Is(err, unix.EAGAIN) {
		t.Fatalf("inherited lifetime was not locked: %v", err)
	}
	if err == nil {
		if err := unix.Flock(int(file.Fd()), unix.LOCK_UN); err != nil {
			t.Fatal(err)
		}
	}
}

func expectDrainReceipt(t *testing.T, path, want string) {
	t.Helper()
	if err := waitDrainFile(path); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != want {
		t.Fatalf("invalid receipt %q: %v", got, err)
	}
}

// The initiator exits without defers. The reexecuted holder retains only a
// duplicate of the real lifetime lock, and reports its own readiness and exit.
func TestReleaseDrainProcess(t *testing.T) {
	mode := os.Getenv("FAROL_DRAIN_TEST_MODE")
	if mode == "holder" {
		file := os.NewFile(3, "lifetime")
		if file == nil {
			os.Exit(11)
		}
		if err := publishDrainFile(os.Getenv("FAROL_DRAIN_READY"), "ready"); err != nil {
			os.Exit(12)
		}
		if err := waitDrainFile(os.Getenv("FAROL_DRAIN_RELEASE")); err != nil {
			os.Exit(13)
		}
		if err := file.Close(); err != nil {
			os.Exit(14)
		}
		if err := publishDrainFile(os.Getenv("FAROL_DRAIN_EXITED"), "released"); err != nil {
			os.Exit(15)
		}
		os.Exit(0)
	}
	if mode == "initiator" {
		drain, err := container.ReleaseDrain(context.Background(), os.Getenv("FAROL_DRAIN_STATE"), func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		dup, err := drain.Duplicate()
		if err != nil {
			t.Fatal(err)
		}
		child := exec.Command(os.Args[0], "-test.run=^TestReleaseDrainProcess$")
		for _, entry := range os.Environ() {
			if !strings.HasPrefix(entry, "FAROL_DRAIN_TEST_MODE=") {
				child.Env = append(child.Env, entry)
			}
		}
		child.Env = append(child.Env, "FAROL_DRAIN_TEST_MODE=holder")
		child.ExtraFiles = []*os.File{dup}
		if err := child.Start(); err != nil {
			t.Fatal(err)
		}
		if err := waitDrainFile(os.Getenv("FAROL_DRAIN_READY")); err != nil {
			_ = child.Process.Kill()
			t.Fatal(err)
		}
		os.Exit(0)
	}
	state, marker := releaseDrainFixture(t)
	ready, release, exited := filepath.Join(state, "ready"), filepath.Join(state, "release"), filepath.Join(state, "exited")
	t.Cleanup(func() { _ = os.WriteFile(release, []byte("release"), 0600); _ = waitDrainFile(exited) })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestReleaseDrainProcess$")
	cmd.Env = append(os.Environ(), "FAROL_DRAIN_TEST_MODE=initiator", "FAROL_DRAIN_STATE="+state, "FAROL_DRAIN_READY="+ready, "FAROL_DRAIN_RELEASE="+release, "FAROL_DRAIN_EXITED="+exited)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("initiator: %v: %s", err, out)
	}
	expectDrainReceipt(t, ready, "ready")
	assertLifetimeAvailable(t, state, false)
	before, err := os.Stat(marker)
	if err != nil || !before.IsDir() {
		t.Fatal("missing crash marker", err)
	}
	if drain, err := container.ReleaseDrain(context.Background(), state, func() error { return nil }); err == nil {
		_ = drain.Close()
		t.Fatal("admitted while inherited lifetime was held")
	}
	if err := publishDrainFile(release, "release"); err != nil {
		t.Fatal(err)
	}
	expectDrainReceipt(t, exited, "released")
	assertLifetimeAvailable(t, state, true)
	// A new attempt reaches the old marker only after the holder releases its fd.
	if drain, err := container.ReleaseDrain(context.Background(), state, func() error { return nil }); err == nil {
		_ = drain.Close()
		t.Fatal("admitted stale drain marker")
	}
	after, err := os.Stat(marker)
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("crash marker changed", err)
	}
}

func TestReleaseDrainCleanAndForeignMarker(t *testing.T) {
	t.Run("clean", func(t *testing.T) {
		state, marker := releaseDrainFixture(t)
		drain, err := container.ReleaseDrain(context.Background(), state, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if err := drain.Check(context.Background()); err != nil {
			t.Fatal(err)
		}
		if err := drain.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(marker); !errors.Is(err, fs.ErrNotExist) {
			t.Fatal("marker remains", err)
		}
		next, err := container.ReleaseDrain(context.Background(), state, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if err := next.Close(); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("foreign", func(t *testing.T) {
		state, marker := releaseDrainFixture(t)
		if err := os.Mkdir(marker, 0700); err != nil {
			t.Fatal(err)
		}
		sentinel := filepath.Join(marker, "sentinel")
		if err := os.WriteFile(sentinel, []byte("foreign"), 0600); err != nil {
			t.Fatal(err)
		}
		before, err := os.Stat(marker)
		if err != nil {
			t.Fatal(err)
		}
		if drain, err := container.ReleaseDrain(context.Background(), state, func() error { return nil }); err == nil {
			_ = drain.Close()
			t.Fatal("adopted foreign marker")
		}
		after, err := os.Stat(marker)
		if err != nil || !os.SameFile(before, after) {
			t.Fatal("foreign marker changed", err)
		}
		data, err := os.ReadFile(sentinel)
		if err != nil || string(data) != "foreign" {
			t.Fatal("foreign sentinel changed", err)
		}
	})
}

func TestReleaseDrainRefusesStaleMutationLoan(t *testing.T) {
	for _, name := range []string{"cancelled origin", "replaced lifetime"} {
		t.Run(name, func(t *testing.T) {
			state, _ := releaseDrainFixture(t)
			origin, cancel := context.WithCancel(t.Context())
			defer cancel()
			d, err := container.ReleaseDrain(origin, state, func() error { return nil })
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if name == "cancelled origin" {
				cancel()
			} else {
				path := filepath.Join(state, "secure-mcp-connector", "computer-authority", "mcp-lifecycle", "lifetime.lock")
				if err := os.Rename(path, path+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, nil, 0600); err != nil {
					t.Fatal(err)
				}
			}
			f, err := d.MutationDirectory(t.Context())
			if f != nil {
				_ = f.Close()
			}
			if f != nil || err == nil {
				t.Fatal("lent a mutation after loss of lifetime")
			}
		})
	}
}

// A closed update tells an exclusion that it left behind from one that it never
// had by this classification alone.
func TestReleaseDrainSaysWhenItsExclusionIsUnaccounted(t *testing.T) {
	plant := func(t *testing.T, marker string) {
		if err := os.WriteFile(filepath.Join(marker, "foreign"), nil, 0600); err != nil {
			t.Error(err)
		}
	}
	t.Run("not removed", func(t *testing.T) {
		state, marker := releaseDrainFixture(t)
		drain, err := container.ReleaseDrain(t.Context(), state, func() error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		plant(t, marker)
		if err := drain.Close(); !failure.Marked(err) {
			t.Fatal("reported as given up", err)
		}
	})
	t.Run("published and not verified", func(t *testing.T) {
		state, marker := releaseDrainFixture(t)
		drain, err := container.ReleaseDrain(t.Context(), state, func() error {
			if _, err := os.Lstat(marker); err != nil {
				return nil
			}
			plant(t, marker)
			return errors.New("the profile changed")
		})
		if drain != nil || !failure.Marked(err) {
			t.Fatal("reported as refused", err)
		}
	})
	t.Run("undone", func(t *testing.T) {
		state, marker := releaseDrainFixture(t)
		drain, err := container.ReleaseDrain(t.Context(), state, func() error {
			if _, err := os.Lstat(marker); err != nil {
				return nil
			}
			return errors.New("the profile changed")
		})
		if _, left := os.Lstat(marker); drain != nil || err == nil || failure.Marked(err) || !errors.Is(left, fs.ErrNotExist) {
			t.Fatal(err, left)
		}
	})
	t.Run("held by another", func(t *testing.T) {
		state, marker := releaseDrainFixture(t)
		if err := os.Mkdir(marker, 0700); err != nil {
			t.Fatal(err)
		}
		if drain, err := container.ReleaseDrain(t.Context(), state, func() error { return nil }); drain != nil || err == nil || failure.Marked(err) {
			t.Fatal(err)
		}
	})
}
