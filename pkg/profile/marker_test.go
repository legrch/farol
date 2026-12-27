//go:build darwin || linux

package profile

import (
	"os"
	"path/filepath"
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

// The probe for a newer build answers before the full check and never blocks.
func TestRefuseNewerReadsOnlyARegularMarker(t *testing.T) {
	state := stateDirectory(t)
	root, err := unix.Open(state, OpenFlags, 0)
	check(t, err)
	defer unix.Close(root)
	check(t, refuseNewer(root))
	marker := filepath.Join(state, "profile.json")
	check(t, unix.Mkfifo(marker, 0600))
	check(t, refuseNewer(root))
	if _, err := Open(state, "computer"); err != nil {
		t.Fatal(err)
	}
	check(t, os.Remove(marker))
	check(t, os.WriteFile(marker, []byte(`{"schema":"farol-native-profile/3"}`), 0644))
	refusedAs(t, refuseNewer(root), Newer)
	check(t, os.WriteFile(marker, make([]byte, markerMax+1), 0644))
	refusedAs(t, refuseNewer(root), Storage)
}
