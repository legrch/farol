//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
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
	r := h.hold()
	folder, _, err := r.enter(r.folder, one)
	h.check(err)
	defer func() { _ = folder.Close() }()
	var seen []string
	h.check(r.walk(t.Context(), &level{folder: folder}, func(_ *level, name string, flags int) error {
		if flags == unix.AT_REMOVEDIR {
			name += "/"
		}
		seen = append(seen, name)
		return nil
	}))
	for _, pair := range [][2]string{{"build-identity.json", "app/"}, {"app/", "Resources/"}, {"Resources/", "Contents/"}, {"link", "Contents/"}, {"Contents/", "previous.app/"}} {
		first, then := slices.Index(seen, pair[0]), slices.Index(seen, pair[1])
		if first < 0 || then < first {
			t.Error(pair, seen)
		}
	}
	if len(seen) != 9 {
		t.Error(seen)
	}
}

func TestAWalkEndsWhenTheCoreDoes(t *testing.T) {
	h := newHome(t)
	r := h.hold()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := r.walk(ctx, &level{folder: r.folder}, func(*level, string, int) error { t.Error("visited"); return nil }); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
