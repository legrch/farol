//go:build darwin || linux

package lock

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestSlotClaimSurvivesExchangeAcrossProfiles(t *testing.T) {
	parent, other := setup(t), setup(t)
	until := time.Now().Add(time.Minute)
	first, err := AcquireSlot(t.Context(), parent.dir, until)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if first != nil {
			_ = first.Close()
		}
	}()
	second, err := os.Open(parent.path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	rival := Directory{File: second, Identity: parent.dir.Identity}
	unrelated, err := AcquireSlot(t.Context(), other.dir, until)
	if err != nil {
		t.Fatal(err)
	}
	defer unrelated.Close()
	app := filepath.Join(parent.path, "Farol.app")
	if err := os.Mkdir(app, 0700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if i == 1 {
			if err := os.Rename(app, app+".old"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(app, 0700); err != nil {
				t.Fatal(err)
			}
		}
		if i == 2 {
			if err := os.Rename(app, app+".target"); err != nil {
				t.Fatal(err)
			}
			if err := os.Rename(app+".old", app); err != nil {
				t.Fatal(err)
			}
		}
		if err := first.Verify(t.Context()); err != nil {
			t.Fatal(err)
		}
		got, err := AcquireSlot(t.Context(), rival, until)
		if got != nil {
			_ = got.Close()
			t.Fatal("second profile acquired the same installation")
		}
		failure(t, err, "update_busy", false, false)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	first = nil
	got, err := AcquireSlot(t.Context(), rival, until)
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSlotRejectsChangedParentAndExpiredScope(t *testing.T) {
	first, other := setup(t), setup(t)
	changed := Directory{File: other.dir.File, Identity: first.dir.Identity}
	got, err := AcquireSlot(t.Context(), changed, time.Now().Add(time.Minute))
	if got != nil {
		t.Fatal("wrong parent")
	}
	failure(t, err, "lock_parent_changed", false, false)
	if got, err = AcquireSlot(t.Context(), first.dir, time.Now().Add(-time.Second)); got != nil || err == nil {
		t.Fatal("expired scope")
	}
}

func TestSlotRetainSurvivesOriginalAndInheritedClose(t *testing.T) {
	parent, other := setup(t), setup(t)
	until := time.Now().Add(time.Minute)
	original, err := AcquireSlot(t.Context(), parent.dir, until)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	retained, err := original.Retain(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer retained.Close()
	flags, err := unix.FcntlInt(retained.lease.owner.file.Fd(), unix.F_GETFD, 0)
	if err != nil || flags&unix.FD_CLOEXEC == 0 {
		t.Fatalf("duplicate must be close-on-exec: flags=%d err=%v", flags, err)
	}
	if retained.lease.owner.until.After(original.lease.owner.until) {
		t.Fatal("retention extended deadline")
	}
	if got, err := retained.Retain(t.Context()); err == nil || got != nil {
		t.Fatal("retained slot retained again")
	}
	if err := retained.StartWithSlot(t.Context(), func(*os.File, Identity) error { t.Fatal("retained slot lent"); return nil }); err == nil {
		t.Fatal("retained slot was lendable")
	}
	var child *Slot
	if err := original.StartWithSlot(t.Context(), func(file *os.File, _ Identity) error {
		var err error
		child, err = InheritSlot(t.Context(), parent.dir, file, until)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	defer child.Close()
	if got, err := child.Retain(t.Context()); err == nil || got != nil {
		t.Fatal("inherited slot retained")
	}
	if err := original.Close(); err != nil {
		t.Fatal(err)
	}
	if err := child.Close(); err != nil {
		t.Fatal(err)
	}
	second, err := os.Open(parent.path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	rival := Directory{File: second, Identity: parent.dir.Identity}
	if got, err := AcquireSlot(t.Context(), rival, until); got != nil || err == nil {
		if got != nil {
			got.Close()
		}
		t.Fatal("rival acquired retained slot")
	} else {
		failure(t, err, "update_busy", false, false)
	}
	free, err := AcquireSlot(t.Context(), other.dir, until)
	if err != nil {
		t.Fatal(err)
	}
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
	if err := retained.Close(); err != nil {
		t.Fatal(err)
	}
	free, err = AcquireSlot(t.Context(), rival, until)
	if err != nil {
		t.Fatal(err)
	}
	if err := free.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestSlotRetainRejectsCanceledAndClosed(t *testing.T) {
	parent := setup(t)
	slot, err := AcquireSlot(t.Context(), parent.dir, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := slot.Retain(ctx); err == nil || got != nil {
		t.Fatal("retained with canceled context")
	}
	if err := slot.Close(); err != nil {
		t.Fatal(err)
	}
	if got, err := slot.Retain(t.Context()); err == nil || got != nil {
		t.Fatal("retained closed slot")
	}
}
