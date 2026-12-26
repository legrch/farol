//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

// only is the one image that has the name.
func (h *home) only(name string) sweep.Image {
	h.Helper()
	found, err := h.hold().Settle(h.Context())
	h.check(err)
	for _, image := range found.Images {
		if image.Name == name {
			return image
		}
	}
	h.Fatal("no", name)
	return sweep.Image{}
}

// retire retires previous.app.
func (h *home) retire(r *root) sweep.Image {
	h.Helper()
	image := h.only("previous.app")
	h.check(r.Prove(h.Context(), image))
	retired, err := r.Retire(image)
	h.check(err)
	return retired
}

func TestAnImageIsRetiredAndGetsItsNameBack(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	r := h.hold()
	image := h.only("previous.app")
	if _, err := r.Retire(image); !errors.Is(err, errUnproven) {
		t.Error(err)
	}
	h.check(r.Prove(t.Context(), image))
	retired, err := r.Retire(image)
	h.check(err)
	if h.retired(one) != h.at(one, retired.Now()) || len(h.images()) != 3 {
		t.Error(h.images())
	}
	if err := r.Prove(t.Context(), image); err == nil {
		t.Error("it still has its name")
	}
	h.check(r.Prove(t.Context(), retired))
	h.check(r.Restore(retired))
	h.wantImages(one + "/previous.app")
	h.check(r.Prove(t.Context(), image))
}

// Nothing is replaced by a rename, there or back.
func TestNoRenameReplacesAnything(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	r := h.hold()
	retired := h.retire(r)
	h.note(h.at(one, "previous.app"))
	if err := r.Restore(retired); !errors.Is(err, unix.EEXIST) {
		t.Error(err)
	}
	if len(h.notes()) != 1 {
		t.Error("the note is gone")
	}
}

// Another folder has the image's place, and its own was taken meanwhile.
func TestADisplacedFolderIsKept(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	move, moves := h.system.move, 0
	h.system.move = func(dir int, from, to string) error {
		if strings.HasSuffix(from, draft) {
			return move(dir, from, to)
		}
		if moves++; moves == 1 {
			h.check(os.Rename(h.at(one, "previous.app"), h.at("aside")))
			h.note(h.at(one, "previous.app"))
		} else {
			h.note(h.at(one, "previous.app"))
		}
		return move(dir, from, to)
	}
	if kept := h.start(running); !said(kept, "previous.app", errDisplaced) {
		t.Error(kept)
	}
	h.healthy()
	h.start(running)
	if len(h.notes()) != 2 {
		t.Error("a note is gone")
	}
	if _, err := os.Stat(h.retired(one) + "/note"); err != nil {
		t.Error(err)
	}
}

func TestARemovalThatIsStoppedIsFinishedLater(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	r := h.hold()
	retired := h.retire(r)
	ctx, cancel := context.WithCancel(t.Context())
	r.system.unlink = func(dir int, name string, flags int) error { cancel(); return unix.Unlinkat(dir, name, flags) }
	if err := r.Remove(ctx, retired); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	h.retired(one)
	if kept := h.start(running); len(kept) != 0 {
		t.Error(kept)
	}
	h.wantImages()
}

// What was added to or exchanged in an image whose removal has begun keeps all that is
// left of it.
func TestAHalfRemovedImageWithSomethingUnlistedStays(t *testing.T) {
	inside := "Contents/Resources/app"
	for name, change := range map[string]func(h *home, app string){
		"a folder beside the contents": func(h *home, app string) { h.note(filepath.Join(app, "beside")) },
		"a file further down":          func(h *home, app string) { h.note(filepath.Join(app, inside)) },
		"another folder": func(h *home, app string) {
			h.check(os.Rename(filepath.Join(app, inside), filepath.Join(h.profile, "aside")))
			h.note(filepath.Join(app, inside))
		},
		"another file": func(h *home, app string) {
			file := filepath.Join(app, inside, identity)
			h.check(os.WriteFile(file+"~", []byte(note), 0o600))
			h.check(os.Rename(file+"~", file))
		},
	} {
		for _, folder := range []string{one, sweep.Captures} {
			t.Run(name, func(t *testing.T) {
				h := newHome(t)
				if folder == one {
					h.operation(one, "previous.app")
				} else {
					h.capture(earlier, "old")
				}
				h.system.unlink = func(int, string, int) error { return errDead }
				h.start(running)
				h.healthy()
				app := h.retired(folder)
				if folder != one {
					app = filepath.Join(app, application)
				}
				// Some of it went before the process died.
				h.check(os.Remove(filepath.Join(app, "Contents/link")))
				change(h, app)
				if kept := h.start(running); len(kept) != 1 || !said(kept, sweep.Prefix, errUnlisted) {
					t.Error(kept)
				}
				if _, err := os.Stat(filepath.Join(app, "Contents/executable")); err != nil || len(h.notes()) != 1 {
					t.Error("something went", err)
				}
				if _, err := os.Stat(h.retired(folder) + intentSuffix); err != nil {
					t.Error("the record is gone", err)
				}
			})
		}
	}
}

// What appears in the middle of a removal ends it.
func TestWhatIsExchangedInTheRemovalStays(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	real, exchanged := h.system, false
	h.system.unlink = func(dir int, name string, flags int) error {
		if !exchanged {
			exchanged = true
			// The folder of the entry that goes is another one by the time it is
			// looked at again.
			at := filepath.Join(h.retired(one), "Contents")
			h.check(os.Rename(at, filepath.Join(h.profile, "aside")))
			h.note(at)
		}
		return real.unlink(dir, name, flags)
	}
	if kept := h.start(running); !said(kept, one, errChanged) || len(h.notes()) != 1 {
		t.Error(kept, h.notes())
	}
	h.system = real
	if kept := h.start(running); !said(kept, one, errUnlisted) || len(h.notes()) != 1 {
		t.Error(kept, h.notes())
	}
}

// A held folder that is moved away takes its entries along.
func TestAFolderThatIsMovedAwayKeepsItsEntries(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	for _, name := range []string{"a", "b", "c"} {
		h.write(filepath.Join(sweep.Root, one, "previous.app/Contents/Resources/app", name), "x")
	}
	h.record(one, "completed", digest(h.at(one, "previous.app")))
	outside, real := filepath.Join(h.profile, "outside"), h.system
	h.system.unlink = func(dir int, name string, flags int) error {
		if _, err := os.Stat(outside); err != nil && slices.Contains([]string{"a", "b", "c", identity}, name) {
			h.check(os.Rename(filepath.Join(h.retired(one), "Contents"), outside))
		}
		return real.unlink(dir, name, flags)
	}
	kept := h.start(running)
	left, err := os.ReadDir(filepath.Join(outside, "Resources/app"))
	if err != nil || len(left) != 3 || !said(kept, one, errChanged) {
		t.Error(err, len(left), kept)
	}
	if _, err := os.Stat(h.retired(one) + intentSuffix); err != nil {
		t.Error("the record is gone", err)
	}
}

// One entry that cannot go keeps itself and the folders above it.
func TestAnEntryThatStaysDoesNotKeepTheOthers(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	stuck, real, tries := errors.New("it is stuck"), h.system, 0
	h.system.unlink = func(dir int, name string, flags int) error {
		if name == "executable" || name == "link" {
			tries++
			return stuck
		}
		return real.unlink(dir, name, flags)
	}
	if kept := h.start(running); len(kept) != 1 || strings.Count(kept[0], stuck.Error()) != 2 || tries != 2 {
		t.Error(kept, tries)
	}
	left, err := os.ReadDir(filepath.Join(h.retired(one), "Contents"))
	if err != nil || len(left) != 2 {
		t.Error(left, err)
	}
	h.healthy()
	if kept := h.start(running); len(kept) != 0 {
		t.Error(kept)
	}
	h.wantImages()
}
