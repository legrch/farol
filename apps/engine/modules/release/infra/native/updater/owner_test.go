package updater

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/release/infra/native/lock"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/route"
)

func TestTransferredAdmissionNeverFallsBack(t *testing.T) {
	parent, identity := borrowedState(t, t.TempDir())
	files := route.Files{Applications: parent, ApplicationsIdentity: identity}
	directory := lock.Directory{File: parent, Identity: lock.Identity(identity)}
	ctx, until := t.Context(), time.Now().Add(time.Minute)
	verify := func(context.Context) error { return nil }
	take := func(a *closedAdmission, f *os.File) error {
		return takeSlot(ctx, files, until, &a.slotAttempted, &a.slotFailed, &a.slotOwner, verify, f)
	}
	rejected := &closedAdmission{}
	if err := take(rejected, parent); err == nil || rejected.slotOwner != nil {
		t.Fatal("acquired instead of inheriting")
	}
	original, err := lock.AcquireSlot(ctx, directory, until)
	if err != nil {
		t.Fatal(err)
	}
	defer original.Close()
	accepted := &closedAdmission{}
	if err = original.StartWithSlot(ctx, func(f *os.File, _ lock.Identity) error {
		if take(rejected, f) == nil {
			t.Fatal("retried refused inheritance")
		}
		return take(accepted, f)
	}); err != nil {
		t.Fatal(err)
	}
	if err = original.Close(); err != nil {
		t.Fatal(err)
	}
	if other, err := lock.AcquireSlot(ctx, directory, until); err == nil || other != nil {
		t.Fatal("lost custody after sender closed")
	}
	if err = accepted.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := lock.AcquireSlot(ctx, directory, until)
	if err != nil {
		t.Fatal(err)
	}
	if err = other.Close(); err != nil {
		t.Fatal(err)
	}
}
