//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/sweep"
)

// only is the one image that has the name.
func (h *home) only(name string) sweep.Image {
	h.Helper()
	found, err := h.hold().Settle()
	h.check(err)
	for _, image := range found.Images {
		if image.Name == name {
			return image
		}
	}
	h.Fatal("no", name)
	return sweep.Image{}
}

func TestAnImageIsRetiredAndGetsItsNameBack(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	r := h.hold()
	image := h.only("previous.app")
	retired, err := r.Retire(image)
	h.check(err)
	if h.retired(one) != h.at(one, retired.Now()) || len(h.images()) != 3 {
		t.Error(h.images())
	}
	if err := r.Whole(t.Context(), image); err == nil {
		t.Error("it still has its name")
	}
	h.check(r.Whole(t.Context(), retired))
	h.check(r.Restore(retired))
	h.wantImages(one + "/previous.app")
	h.check(r.Whole(t.Context(), image))
}

// Nothing is replaced by a rename, there or back.
func TestNoRenameReplacesAnything(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	r := h.hold()
	retired, err := r.Retire(h.only("previous.app"))
	h.check(err)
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
		moves++
		if moves == 1 {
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
	retired, err := r.Retire(h.only("previous.app"))
	h.check(err)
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
