//go:build darwin || linux

package preservation

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDirectoryTransferNeverEntersAnotherTree(t *testing.T) {
	for _, kind := range []string{"already present", "replaced after creation", "parent changed", "bad name"} {
		t.Run(kind, func(t *testing.T) {
			s, d, wrapper := sourceFixture(t)
			path := filepath.Join(wrapper, d.name)
			plant := func() {
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(path, "sentinel"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			changed := false
			switch kind {
			case "already present":
				plant()
			case "bad name":
				d.name = "../other"
			default:
				d.guard = func() error {
					if !changed && len(d.folders) > 0 {
						if err := os.Rename(path, path+".old"); err != nil {
							t.Fatal(err)
						}
						plant()
						changed = true
						if kind == "parent changed" {
							return errInventory
						}
					}
					return nil
				}
			}
			if sum, err := s.transfer(t.Context(), d); err == nil || sum != "" {
				t.Fatal("accepted foreign output")
			}
			if len(d.folders) > 0 {
				t.Fatal("kept directories open")
			}
			if kind == "bad name" {
				return
			}
			if kind != "already present" && !changed {
				t.Fatal("guard not reached")
			}
			list, err := os.ReadDir(path)
			if err != nil || len(list) != 1 || list[0].Name() != "sentinel" {
				t.Fatal(list, err)
			}
			if b, err := os.ReadFile(filepath.Join(path, "sentinel")); err != nil || string(b) != "keep" {
				t.Fatal(string(b), err)
			}
		})
	}
}

func checkDirectoryNoReplace(t *testing.T) {
	t.Helper()
	root, parent := inventoryFixture(t)
	for _, name := range []string{"left", "right"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	before, err := os.Stat(filepath.Join(root, "right"))
	if err != nil {
		t.Fatal(err)
	}
	if err := publishDirectory(int(parent.Fd()), "left", "right"); err == nil {
		t.Fatal("replaced existing empty directory")
	}
	after, err := os.Stat(filepath.Join(root, "right"))
	if err != nil || !os.SameFile(before, after) {
		t.Fatal("changed destination", err)
	}
	if err := publishDirectory(int(parent.Fd()), "left", "free"); err != nil {
		t.Fatal(err)
	}
}
