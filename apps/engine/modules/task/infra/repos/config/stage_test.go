package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPublicationConflict(t *testing.T) {
	for _, tc := range []struct {
		name   string
		suffix string
		status string
		delete bool
	}{
		{"exchange", "", "refused", false},
		{"remove", "", "refused", true},
		{"marker", created, "refused", true},
		{"first backup", backups[0], "unknown", false},
		{"second backup", backups[1], "unknown", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fixture(t)
			put(t, f.path, provider)
			if tc.delete {
				put(t, f.path+created, "")
			}
			if tc.status == "unknown" {
				put(t, f.path+tc.suffix, provider)
			}
			target := f.path + tc.suffix
			put(t, target+".next", "concurrent edit")
			want, err := os.Stat(target + ".next")
			if err != nil {
				t.Fatal(err)
			}
			injected := false
			atPublish(f, func(name string) {
				if !injected && name == filepath.Base(target) {
					injected = true
					if err := os.Rename(target+".next", target); err != nil {
						t.Fatal(err)
					}
				}
			})
			run(t, f, tc.status)
			got, err := os.Stat(target)
			if !injected || err != nil || !os.SameFile(want, got) || contents(t, target) != "concurrent edit" {
				t.Fatal("lost concurrent replacement", err)
			}
			if tc.delete && tc.suffix == created && contents(t, f.path) != provider {
				t.Fatal("marker conflict lost the original file")
			}
			if tc.delete && tc.suffix == "" && contents(t, f.path+created) != "" {
				t.Fatal("marker changed")
			}
			if paths, err := filepath.Glob(filepath.Join(filepath.Dir(target), "*.stage")); err != nil || len(paths) != 0 {
				t.Fatal("verified undo left staging", paths, err)
			}
		})
	}
}
