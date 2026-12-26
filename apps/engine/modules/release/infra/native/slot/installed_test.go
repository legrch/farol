//go:build darwin || linux

package slot

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
)

func TestTheSlotHoldsABuildByItsWholeContentAndItsIdentity(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	slot := filepath.Join(home, "Farol.app")
	for _, folder := range []string{"", "Contents", "Contents/Resources", "Contents/Resources/app"} {
		if err := os.Mkdir(filepath.Join(slot, folder), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for from, to := range map[string]string{"oracle-width3.bplist": "Contents/Info.plist", "oracle.json": "Contents/Resources/app/build-identity.json"} {
		data, err := os.ReadFile(filepath.Join("..", "identity", "testdata", from))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(slot, to), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	linked := filepath.Join(home, "Linked.app")
	if err := os.Symlink(slot, linked); err != nil {
		t.Fatal(err)
	}
	// The digest is one of the vectors of the tree package.
	build := release.Build{Digest: "727b301b3e3faa2e90eb6d83a352a723773647490782ba472993bcf30e506178", Version: "1.2.3-preview.4", BuildID: strings.Repeat("a", 64)}
	other, renamed := build, build
	other.Digest, renamed.Version = strings.Repeat("b", 64), "1.2.4"
	for name, row := range map[string]struct {
		slot    string
		build   release.Build
		held    bool
		unknown bool
	}{
		"the build":               {slot, build, true, false},
		"another content":         {slot, other, false, false},
		"another name for it":     {slot, renamed, false, true},
		"nothing":                 {filepath.Join(home, "None.app"), build, false, true},
		"no folder either":        {filepath.Join(home, "none", "Farol.app"), build, false, true},
		"a link to it":            {linked, build, false, true},
		"a path that is relative": {"Farol.app", build, false, true},
	} {
		if held, err := (Installed{}).Holds(t.Context(), row.slot, row.build); held != row.held || (err != nil) != row.unknown {
			t.Errorf("%s: %v, %v", name, held, err)
		}
	}
}
