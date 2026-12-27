//go:build darwin || linux

package updater

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/verification"
	"github.com/legrch/farol/pkg/profile"
)

// Only disposable directory descriptions participate. No profile contents,
// installed application, executable or archive are read by this test.
func TestLocalPackagePhysicalSelection(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mkdir := func(name string) *os.File {
		path := filepath.Join(home, name)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return f
	}
	root := mkdir("Library/Application Support/io.github.legrch.farol")
	slot := mkdir("Applications/Farol.app")
	archive := filepath.Join(home, "selection.zip")
	artifact := filepath.Join(home, "artifact.json")
	for _, file := range []string{archive, artifact} {
		if err := os.WriteFile(file, []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := LocalPackage{Home: home, Location: "legacy", Binding: profile.Binding{Root: root.Name() + "/farol-state/go-core", ProfileID: "test", Device: 1, Inode: 2}, Application: mkdir("package/Farol.app"), Private: mkdir("private"), Recovery: mkdir("recovery"), Artifact: artifact}
	for _, fault := range []string{"none", "binding", "location", "nested", "archive", "canceled", "recovery replaced"} {
		t.Run(fault, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			q := p
			selected := archive
			switch fault {
			case "binding":
				q.Binding.Root += "/other"
			case "location":
				q.Location = "private"
			case "nested":
				q.Private = mkdir("recovery/scratch")
			case "archive":
				selected = filepath.Join(q.Application.Name(), "inside.zip")
				if err := os.WriteFile(selected, []byte("test"), 0600); err != nil {
					t.Fatal(err)
				}
			case "canceled":
				cancel()
			case "recovery replaced":
				if err := os.Rename(p.Recovery.Name(), p.Recovery.Name()+".prior"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(p.Recovery.Name(), 0700); err != nil {
					t.Fatal(err)
				}
			}
			place, err := q.paths(ctx, selected)
			if fault == "none" {
				if err != nil || place != slot.Name() {
					t.Fatal(place, err)
				}
			} else if err == nil {
				t.Fatal("invalid selection accepted", fault)
			}
		})
	}
	for _, dir := range []*os.File{root, slot, p.Private} {
		if entries, err := dir.ReadDir(-1); err != nil || len(entries) != 0 {
			t.Fatal("unexpected effect", entries, err)
		}
	}
}

func TestLocalPackageFailureConsumesTheInitiator(t *testing.T) {
	i := &Initiator{state: &initiatorState{}}
	copy := *i
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	err := i.WithPackage(ctx, LocalPackage{}, release.Build{}, "", nil, func(context.Context, string, download.Archive) error { t.Fatal("unexpected read"); return nil }, func(context.Context, *verification.Target, *Backup) error { t.Fatal("unexpected effect"); return nil })
	if err == nil || !copy.state.spent.Load() {
		t.Fatal("invalid entry reusable")
	}
	if copy.Local(ctx, "", "", profile.Binding{}, nil) == nil {
		t.Fatal("fallback")
	}
}
