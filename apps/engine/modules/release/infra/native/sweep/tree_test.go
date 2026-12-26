//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func (h *home) hold() *root {
	h.Helper()
	opened, err := Disk{h.system}.Open(h.root)
	h.check(err)
	h.Cleanup(opened.Close)
	return opened.(*root)
}

func TestAWalkVisitsAFolderAfterWhatIsInIt(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	r, image := h.hold(), h.only("previous.app")
	h.check(r.Prove(t.Context(), image))
	var seen []string
	h.check(r.within(image, func(_, held *level) error {
		return r.walk(t.Context(), held, r.proven[image.Is], func(_ *level, name string, _ delivery.Identity, flags int) error {
			if flags == unix.AT_REMOVEDIR {
				name += "/"
			}
			seen = append(seen, name)
			return nil
		})
	}))
	for _, pair := range [][2]string{{identity, "app/"}, {"app/", "Resources/"}, {"Resources/", "Contents/"}, {"link", "Contents/"}} {
		first, then := slices.Index(seen, pair[0]), slices.Index(seen, pair[1])
		if first < 0 || then < first {
			t.Error(pair, seen)
		}
	}
	if len(seen) != entries {
		t.Error(seen)
	}
}

func TestAWalkEndsWhenTheCoreDoes(t *testing.T) {
	r := newHome(t).hold()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.walk(ctx, r.top(), nil, func(*level, string, delivery.Identity, int) error { t.Error("visited"); return nil }); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}

// The parent is another one between the look at it and its opening.
func TestAFolderThatIsExchangedBeforeItIsOpenedIsNotEntered(t *testing.T) {
	h := newHome(t)
	h.operation(one, "previous.app")
	real, looked := h.system, false
	h.system.entry = func(dir int, name string) (delivery.Identity, uint32, uint32, error) {
		is, mode, uid, err := real.entry(dir, name)
		if name == one && !looked {
			looked = true
			h.check(os.Rename(h.at(one), h.at("aside")))
			h.operation(one, "previous.app")
		}
		return is, mode, uid, err
	}
	found, err := h.hold().Settle(t.Context())
	h.check(err)
	if len(found.Images) != 1 || !said(found.Kept, one, errChanged) {
		t.Error(found)
	}
}
