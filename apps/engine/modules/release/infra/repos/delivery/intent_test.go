//go:build darwin || linux

package delivery

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func TestADownloadIsRecordedAsTheDesktopReadsIt(t *testing.T) {
	root, r := updateRoot(t), New()
	if pending, err := r.Pending(root); pending != nil || err != nil {
		t.Fatal(pending, err)
	}
	intent := began
	folder := *began.Folder
	intent.Folder = &folder
	text := `{"schema":"farol.update-download-intent/1","buildId":"` + digest + `","archiveSha256":"` + digest +
		`","download":{"phase":"downloading","id":"` + id + `","producer":{"pid":42,"processStart":"Fri Nov 20 10:00:00 2026"}`
	for _, step := range []struct {
		identity *delivery.Identity
		want     string
	}{
		{nil, text + "}}\n"},
		{&delivery.Identity{Device: "1", Inode: "2", Birth: "3"}, text + `,"identity":{"dev":"1","ino":"2","birthtimeNs":"3"}}}` + "\n"},
	} {
		folder.Identity = step.identity
		if err := r.Begin(root, intent); err != nil {
			t.Fatal(err)
		}
		if got := content(t, root, intentFile); got != step.want {
			t.Errorf("record = %s", got)
		}
		at := time.Date(2026, time.November, 20, 10, 0, 0, 0, time.UTC)
		if err := os.Chtimes(filepath.Join(root, intentFile), at, at); err != nil {
			t.Fatal(err)
		}
		want := intent
		want.Written = at.UnixMilli()
		if got, err := r.Pending(root); err != nil || !reflect.DeepEqual(*got, want) {
			t.Errorf("read back %+v, %v", got, err)
		}
	}
	if err := r.Interrupt(root, intent, 1_796_000_000_123); err != nil {
		t.Fatal(err)
	}
	want := `{"schema":"farol.interrupted-download/1","intent":` + strings.TrimSuffix(content(t, root, intentFile), "\n") +
		`,"outcome":"producer-ended-stage-removed","observedAt":"2026-11-30T00:53:20.123Z"}` + "\n"
	if got := content(t, root, interruptedFile); got != want {
		t.Errorf("record = %s, want %s", got, want)
	}
	if err := r.Settle(root); err != nil || names(t, root) != interruptedFile {
		t.Error(names(t, root), err)
	}
	if r.Settle(root) == nil {
		t.Error("a record that is not there was settled")
	}
}

func TestAnUnreadableIntentIsNotWrittenOrTrusted(t *testing.T) {
	root, r := updateRoot(t), New()
	if r.Begin(root, delivery.Intent{BuildID: "short", ArchiveSHA256: digest}) == nil || names(t, root) != "" {
		t.Error("a record that no reader takes was written")
	}
	if err := os.WriteFile(filepath.Join(root, intentFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if pending, err := r.Pending(root); pending != nil || err == nil {
		t.Error("a damaged record is no record", pending, err)
	}
}

func TestAnOldIntentNamesNoFolder(t *testing.T) {
	root := updateRoot(t)
	if err := os.WriteFile(filepath.Join(root, intentFile), []byte(`{"schema":"farol.update-download-intent/1","buildId":"`+digest+`","archiveSha256":"`+digest+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := New().Pending(root); err != nil || got == nil || got.Folder != nil {
		t.Error(got, err)
	}
}

func TestAStandingFenceStaysAsItIs(t *testing.T) {
	root, r := updateRoot(t), New()
	if err := r.Fence(root, "/one"); err != nil {
		t.Fatal(err)
	}
	if err := r.Fence(root, "/two"); err != nil {
		t.Fatal(err)
	}
	if got := content(t, root, fenceFile); got != `{"schema":"farol.update-package-cleanup/1","handle":"/one"}`+"\n" {
		t.Error(got)
	}
}

func reserveFixture() []delivery.Intent {
	first := began
	f := *began.Folder
	first.Folder = &f
	second := first
	g := *first.Folder
	g.Identity = &delivery.Identity{Device: "1", Inode: "2", Birth: "3"}
	second.Folder = &g
	third := second
	h := *second.Folder
	h.Step = delivery.Verifying
	third.Folder = &h
	return []delivery.Intent{first, second, third}
}

func TestReserveNewAdvancesOnlyItsOwnIntent(t *testing.T) {
	root, disk := updateRoot(t), New()
	steps := reserveFixture()
	for _, next := range steps {
		if err := disk.ReserveNew(root, next); err != nil {
			t.Fatalf("reserve %s: %v", next.Folder.Step, err)
		}
		if !disk.OwnsNew(root, next) {
			t.Fatalf("does not own %+v", next)
		}
	}
	if err := disk.ReserveNew(root, steps[2]); err == nil {
		t.Fatal("duplicate transition accepted")
	}
	if !disk.OwnsNew(root, steps[2]) {
		t.Fatal("duplicate changed intent")
	}
}

func TestReserveNewRefusesForeignPending(t *testing.T) {
	for _, when := range []string{"before", "during sync"} {
		for step := range 3 {
			t.Run(when+"/"+string(rune('0'+step)), func(t *testing.T) {
				root, disk := updateRoot(t), New()
				steps := reserveFixture()
				for _, prior := range steps[:step] {
					if err := disk.ReserveNew(root, prior); err != nil {
						t.Fatal(err)
					}
				}
				foreign := steps[step]
				foreign.BuildID = strings.Repeat("b", 64)
				raw, err := encode(intentOf(foreign))
				if err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(root, intentFile)
				if when == "before" {
					if err := os.WriteFile(path, raw, 0600); err != nil {
						t.Fatal(err)
					}
				} else {
					original := disk.system.sync
					injected := false
					disk.system.sync = func(file *os.File) error {
						if err := original(file); err != nil {
							return err
						}
						if !injected {
							injected = true
							return os.WriteFile(path, raw, 0600)
						}
						return nil
					}
				}
				if err := disk.ReserveNew(root, steps[step]); err == nil {
					t.Fatal("foreign intent overwritten")
				}
				got, err := os.ReadFile(path)
				if err != nil || string(got) != string(raw) {
					t.Fatalf("foreign changed: %q %v", got, err)
				}
				if disk.OwnsNew(root, steps[step]) {
					t.Fatal("foreign intent owned")
				}
			})
		}
	}
}

func TestReserveNewOwnsRejectsReady(t *testing.T) {
	root, disk := updateRoot(t), New()
	intent := reserveFixture()[0]
	if err := disk.ReserveNew(root, intent); err != nil {
		t.Fatal(err)
	}
	if !disk.OwnsNew(root, intent) {
		t.Fatal("initial intent not owned")
	}
	if err := os.WriteFile(filepath.Join(root, readyFile), []byte("foreign"), 0600); err != nil {
		t.Fatal(err)
	}
	if disk.OwnsNew(root, intent) {
		t.Fatal("owned alongside foreign ready")
	}
}

func TestFenceOwnedNeverPublishesIntoReplacementRoot(t *testing.T) {
	for _, when := range []string{"before fence", "during sync", "concurrent fence"} {
		t.Run(when, func(t *testing.T) {
			root, r := updateRoot(t), New()
			owner, err := r.Claim(root)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Release()
			swap := func() {
				if err := os.Rename(root, root+".old"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(root, 0700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, "sentinel"), []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if when == "before fence" {
				swap()
			} else {
				r.system.sync = func(file *os.File) error {
					if when == "concurrent fence" {
						if err := os.WriteFile(filepath.Join(root, fenceFile), []byte("other"), 0600); err != nil {
							t.Fatal(err)
						}
					} else {
						swap()
					}
					return file.Sync()
				}
			}
			if r.FenceOwned(root, "/old", owner) == nil {
				t.Fatal("confirmed replacement")
			}
			if when == "concurrent fence" {
				if content(t, root, fenceFile) != "other" {
					t.Fatal("overwrote fence")
				}
			} else if names(t, root) != "sentinel" || content(t, root, "sentinel") != "original" || names(t, root+".old") != "" {
				t.Fatal("wrote to wrong profile")
			}
		})
	}
}

func TestOwnedDigestOnlyNamesMatchingBytes(t *testing.T) {
	root, r := updateRoot(t), New()
	first, other := reserveFixture()[0], reserveFixture()[1]
	if err := r.ReserveNew(root, first); err != nil {
		t.Fatal(err)
	}
	measured := digestOf([]byte(content(t, root, intentFile)))
	if r.OwnedDigest(root, first) != measured || r.OwnedDigest(root, other) != "" {
		t.Fatal("digest not bound to initial bytes")
	}
	if err := r.ReserveNew(root, other); err != nil {
		t.Fatal(err)
	}
	if r.OwnedDigest(root, first) != "" || r.OwnedDigest(root, other) != digestOf([]byte(content(t, root, intentFile))) {
		t.Fatal("stale authorization")
	}
}
