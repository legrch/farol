//go:build darwin || linux

package profile

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

// A marker that changes while it is read is refused: one replaced by another
// file, and one written in place.
func TestOpenRefusesAMarkerReplacedWhileRead(t *testing.T) {
	for name, interfere := range map[string]func(marker string) error{
		"replaced": func(marker string) error {
			raw, err := os.ReadFile(marker)
			if err == nil {
				err = os.WriteFile(marker+".other", raw, 0600)
			}
			if err != nil {
				return err
			}
			return os.Rename(marker+".other", marker)
		},
		"rewritten": func(marker string) error { return os.WriteFile(marker, []byte("{}"), 0600) },
	} {
		t.Run(name, func(t *testing.T) {
			state := stateDirectory(t)
			_, err := Open(state, "computer")
			check(t, err)
			step := func(at string) error {
				if at != "reading" {
					return nil
				}
				return interfere(filepath.Join(state, "go-core", "profile.json"))
			}
			_, err = opener{step: step}.open(state, "computer", false)
			refusedAs(t, err, Storage)
		})
	}
}

// The probe before a first run takes only a missing marker for absence, and
// never blocks.
func TestPreflightReadsOnlyARegularMarker(t *testing.T) {
	state := stateDirectory(t)
	root, err := unix.Open(state, OpenFlags, 0)
	check(t, err)
	defer unix.Close(root)
	preflight := func() error { return opener{}.preflight(root, "computer") }
	check(t, preflight())
	marker := filepath.Join(state, "profile.json")
	check(t, unix.Mkfifo(marker, 0600))
	refusedAs(t, preflight(), Storage)
	check(t, os.Remove(marker))
	check(t, os.WriteFile(marker, []byte("{"), 0600))
	check(t, preflight())
	check(t, os.WriteFile(marker, []byte(`{"computerId":"other"}`), 0600))
	refusedAs(t, preflight(), Storage)
	check(t, os.WriteFile(marker, []byte(`{"schema":"farol-native-profile/3"}`), 0644))
	refusedAs(t, preflight(), Newer)
	check(t, os.WriteFile(marker, make([]byte, markerMax+1), 0644))
	refusedAs(t, preflight(), Storage)
}

// A newer build's marker that cannot be opened, or is read short, is no reason
// to provision: nothing in the profile is made, changed or removed.
func TestOpenKeepsAProfileWhoseMarkerItCannotRead(t *testing.T) {
	newer := []byte(`{"schema":"farol-native-profile/3","computerId":"computer"}`)
	for name, o := range map[string]opener{
		"a failed open": {step: func(at string) error {
			if at == "opening" {
				return unix.EMFILE
			}
			return nil
		}},
		"a short read":  {read: func(fd int, into []byte) (int, error) { return unix.Pread(fd, into[:10], 0) }},
		"a failed read": {read: func(int, []byte) (int, error) { return 0, unix.EIO }},
	} {
		t.Run(name, func(t *testing.T) {
			state := stateDirectory(t)
			check(t, os.Mkdir(filepath.Join(state, "go-core"), 0700))
			check(t, os.WriteFile(filepath.Join(state, "go-core", "profile.json"), newer, 0600))
			check(t, os.WriteFile(filepath.Join(state, "go-core", ".profile-left.tmp"), nil, 0600))
			before := tree(t, state)
			_, err := o.open(state, "computer", false)
			refusedAs(t, err, Storage)
			if after := tree(t, state); !slices.Equal(before, after) {
				t.Fatal(before, after)
			}
		})
	}
}

// Another Computer's marker is refused before anything is made beside it.
func TestOpenKeepsAnotherComputersProfile(t *testing.T) {
	state := stateDirectory(t)
	check(t, os.Mkdir(filepath.Join(state, "go-core"), 0700))
	check(t, os.WriteFile(filepath.Join(state, "go-core", "profile.json"), []byte(`{"schema":"farol-native-profile/2","profileId":"p","computerId":"computer"}`), 0600))
	before := tree(t, state)
	_, err := Open(state, "other")
	refusedAs(t, err, Storage)
	if after := tree(t, state); !slices.Equal(before, after) {
		t.Fatal(before, after)
	}
}
