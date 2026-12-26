//go:build darwin || linux

package sweep

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
)

// An image that is not whole or has anything of somebody else's stays, wherever it is.
func TestAnImageWithAnotherContentStays(t *testing.T) {
	for name, change := range map[string]func(h *home, app string){
		"a note":   func(h *home, app string) { h.note(filepath.Join(app, "Contents/Resources")) },
		"a folder": func(h *home, app string) { h.check(os.Mkdir(filepath.Join(app, "Contents/MacOS"), 0o700)) },
		"a changed file": func(h *home, app string) {
			h.check(os.WriteFile(filepath.Join(app, "Contents/executable"), []byte("mine"), 0o600))
		},
		"an unread file": func(h *home, app string) { h.check(os.Chmod(filepath.Join(app, "Contents/executable"), 0)) },
		"a linked file": func(h *home, app string) {
			h.check(os.Link(filepath.Join(app, "Contents/executable"), filepath.Join(h.profile, "linked")))
		},
		"a missing file":   func(h *home, app string) { h.check(os.Remove(filepath.Join(app, "Contents/link"))) },
		"no contents":      func(h *home, app string) { h.check(os.RemoveAll(filepath.Join(app, "Contents"))) },
		"a file of Finder": func(h *home, app string) { h.check(os.WriteFile(filepath.Join(app, finder), []byte("x"), 0o600)) },
	} {
		for _, image := range []string{one + "/previous.app", one + "/failed.app", one + "/staged.app", one + "/launch-Farol.app", sweep.Captures + "/" + earlier} {
			t.Run(name, func(t *testing.T) {
				h := newHome(t)
				app := h.at(image)
				if filepath.Dir(image) == one {
					h.operation(one, filepath.Base(image))
					if image != one+"/previous.app" {
						h.journal(one, "rolled_back")
					}
				} else {
					h.capture(earlier, "old")
					app = filepath.Join(app, application)
				}
				change(h, app)
				before := count(h, app)
				if kept := h.start(running); len(kept) != 1 || !said(kept, image, errContent) {
					t.Error(kept)
				}
				h.wantImages(image)
				if count(h, app) != before {
					t.Error("it changed")
				}
			})
		}
	}
}

// count is how many entries the image has. One with a file that cannot be read has no
// digest.
func count(h *home, app string) int {
	h.Helper()
	found := 0
	h.check(filepath.Walk(app, func(_ string, _ os.FileInfo, err error) error { found++; return err }))
	return found
}

// The digest of the other side of the update is that of another application.
func TestABundleIsMeasuredAgainstItsOwnSide(t *testing.T) {
	h := newHome(t)
	h.operation(one)
	h.bundle(one+"/previous.app", "new")
	h.operation(two)
	h.journal(two, "cancelled")
	h.bundle(two+"/staged.app", "old")
	if kept := h.start(running); len(kept) != 2 {
		t.Error(kept)
	}
	h.wantImages(one+"/previous.app", two+"/staged.app")
}

// The helper ended between the exchange and the rename, and the next start settled
// the operation by what is installed.
func TestWhatAnInterruptedExchangeLeftGoes(t *testing.T) {
	h := newHome(t)
	h.operation(one)
	h.bundle(one+"/staged.app", "old")
	h.operation(two)
	h.journal(two, "rolled_back")
	h.bundle(two+"/previous.app", "new")
	if kept := h.start(running); len(kept) != 0 {
		t.Error(kept)
	}
	h.wantImages()
}

// The Finder writes it into every folder that somebody opens.
func TestTheFileOfTheFinderGoesWithACapture(t *testing.T) {
	for _, folder := range []bool{false, true} {
		h := newHome(t)
		h.capture(earlier, "old")
		image := filepath.Join(sweep.Captures, earlier)
		if folder {
			h.note(h.at(image, finder))
			if kept := h.start(running); !said(kept, earlier, errBeside) || len(h.notes()) != 1 {
				t.Error(kept)
			}
			continue
		}
		h.write(filepath.Join(sweep.Root, image, finder), "x")
		if kept := h.start(running); len(kept) != 0 {
			t.Error(kept)
		}
		h.wantImages()
	}
}

func TestAnImageWithTooManyEntriesStays(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	r := h.hold()
	list := inventory{}
	for at := range most {
		list[string(rune(0x10000+at))] = item{}
	}
	if _, _, err := r.add(list, int(r.folder.Fd()), one); !errors.Is(err, errMany) {
		t.Error(err)
	}
}

// Every entry is on the list by what tells it from another one.
func TestAnEntryIsListedByItsKindInodeAndBirth(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	for at, kind := range map[string]string{"Contents": "folder", "Contents/executable": "file", "Contents/link": "link"} {
		is, mode, _, err := deliveryrepo.Metadata(unix.AT_FDCWD, h.at(one, "previous.app", at))
		h.check(err)
		if got := itemOf(mode, is); got != (item{kind, is.Inode, is.Birth}) {
			t.Error(at, got)
		}
	}
	if itemOf(unix.S_IFIFO, delivery.Identity{})[0] != "other" {
		t.Error("a pipe")
	}
}
