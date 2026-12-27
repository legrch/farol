//go:build darwin || linux

package profile

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"
)

// Every effect of a first run, in order.
var firstRunSteps = []string{"root", "computer", "computer/mutations", "chat", "task", "temporary", "written", "synced", "linked"}

// completes opens what an interrupted first run left: it asks to create, one
// marker names the profile and nothing unnamed stays.
func completes(t *testing.T, state string) Opened {
	t.Helper()
	opened, err := Open(state, "computer")
	check(t, err)
	if !opened.Create || !opened.Mutations {
		t.Fatalf("opened %+v", opened)
	}
	entries, err := os.ReadDir(opened.Binding.Root)
	check(t, err)
	var found []string
	for _, entry := range entries {
		found = append(found, entry.Name())
	}
	if !slices.Equal(found, []string{"chat", "computer", "profile.json", "task"}) {
		t.Fatal(found)
	}
	again, err := Open(state, "computer")
	check(t, err)
	if again != opened {
		t.Fatalf("opened %+v, then %+v", opened, again)
	}
	return opened
}

func TestFirstRunKilledAfterEachStep(t *testing.T) {
	if step := os.Getenv("FAROL_TEST_KILL_STEP"); step != "" {
		_, err := opener{step: func(at string) error {
			if at == step {
				_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
				select {}
			}
			return nil
		}}.open(os.Getenv("FAROL_TEST_KILL_STATE"), "computer", false)
		t.Fatal("not killed", err)
	}
	executable, err := os.Executable()
	check(t, err)
	for _, step := range firstRunSteps {
		t.Run(step, func(t *testing.T) {
			state := stateDirectory(t)
			child := exec.Command(executable, "-test.run=^TestFirstRunKilledAfterEachStep$")
			child.Env = append(os.Environ(), "FAROL_TEST_KILL_STEP="+step, "FAROL_TEST_KILL_STATE="+state)
			out, err := child.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.Sys().(syscall.WaitStatus).Signal() != syscall.SIGKILL {
				t.Fatal(err, string(out))
			}
			completes(t, state)
		})
	}
}

// A failed step refuses, and the next run completes it. A disk that takes no
// write is said by its errno name, as the desktop knows it.
func TestFirstRunFails(t *testing.T) {
	for errno, code := range map[error]Code{unix.ENOSPC: DiskFull, unix.EDQUOT: DiskQuota, unix.EROFS: DiskReadOnly, unix.EIO: Storage} {
		for _, step := range firstRunSteps {
			state := stateDirectory(t)
			_, err := opener{step: func(at string) error {
				if at == step {
					return errno
				}
				return nil
			}}.open(state, "computer", false)
			refusedAs(t, err, code)
			completes(t, state)
		}
	}
}

// Two provisioners at once name one profile, and both read that.
func TestTwoProvisioners(t *testing.T) {
	for _, step := range []string{"task", "temporary", "written", "synced", "linked"} {
		t.Run(step, func(t *testing.T) {
			state := stateDirectory(t)
			var other Opened
			first, err := opener{step: func(at string) error {
				if at != step {
					return nil
				}
				var err error
				other, err = Open(state, "computer")
				return err
			}}.open(state, "computer", false)
			check(t, err)
			if first.Binding != other.Binding || !first.Create || !other.Create {
				t.Fatalf("%+v and %+v", first, other)
			}
			completes(t, state)
		})
	}
	for range 20 {
		state := stateDirectory(t)
		var opened [2]Opened
		var group sync.WaitGroup
		for i := range opened {
			group.Go(func() { opened[i], _ = Open(state, "computer") })
		}
		group.Wait()
		done := completes(t, state)
		if opened[0] != (Opened{}) && opened[0] != done || opened[1] != (Opened{}) && opened[1] != done || opened == [2]Opened{} {
			t.Fatalf("%+v, then %+v", opened, done)
		}
	}
}

// A cut marker that another provisioner made whole after it was judged stays.
func TestRemoveCutKeepsAMarkerMadeWhole(t *testing.T) {
	state := stateDirectory(t)
	root, err := unix.Open(state, OpenFlags, 0)
	check(t, err)
	defer unix.Close(root)
	marker := filepath.Join(state, "profile.json")
	check(t, os.WriteFile(marker, []byte("{"), 0600))
	judged, err := opener{}.marked(root)
	check(t, err)
	check(t, os.WriteFile(marker, []byte("{}"), 0600))
	check(t, opener{}.removeCut(root, judged))
	if _, err := os.Lstat(marker); err != nil || !judged.cut {
		t.Fatal(judged, err)
	}
	check(t, os.WriteFile(marker, []byte("{"), 0600))
	judged, err = opener{}.marked(root)
	check(t, err)
	check(t, opener{}.removeCut(root, judged))
	if _, err := os.Lstat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// Of two engines over a marker that was cut, the second cannot remove what the
// first makes: it is refused while the first looks and removes.
func TestRemoveCutLetsNoOtherIn(t *testing.T) {
	state := stateDirectory(t)
	root := filepath.Join(state, directory)
	check(t, os.Mkdir(root, 0700))
	check(t, os.WriteFile(filepath.Join(root, markerName), []byte("{"), 0600))
	asked := 0
	first, err := opener{step: func(at string) error {
		if at == "judged" {
			asked++
			_, err := Open(state, "computer")
			refusedAs(t, err, Storage)
		}
		return nil
	}}.open(state, "computer", false)
	check(t, err)
	if asked != 1 || completes(t, state) != first {
		t.Fatal(asked, first)
	}
}

func TestNewIDIsAVersionFourUUID(t *testing.T) {
	first, second := NewID(), NewID()
	if first == second || len(first) != 36 || first[14] != '4' || !ValidID(first) {
		t.Fatal(first, second)
	}
}
