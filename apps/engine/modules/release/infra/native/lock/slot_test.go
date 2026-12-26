//go:build darwin || linux

package lock

import (
	"os"
	"path/filepath"
	"testing"
	"time"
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
