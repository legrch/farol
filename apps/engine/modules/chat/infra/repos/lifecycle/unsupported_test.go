//go:build !darwin && !linux

package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestUnsupportedPlatformNeverOpensWritesOrInspects(t *testing.T) {
	ctx, root, scope, limits := context.Background(), Root{}, journal.Scope{}, Limits{}
	refused := func(name string, absent bool, err error) {
		t.Helper()
		var failed *Failure
		if !absent || !errors.As(err, &failed) || failed.Code != Unavailable || failed.OutcomeUnknown {
			t.Fatalf("%s: absent=%v %v", name, absent, err)
		}
	}
	opened, err := openDisk(ctx, root)
	refused("open", opened == nil, err)
	retired, err := openRetiredDisk(ctx, root)
	refused("retired", retired == nil, err)
	raw, err := new(disk).read(1)
	refused("read", raw == nil, err)
	refused("create", true, new(disk).create(ctx, []byte("x")))
	refused("replace", true, new(disk).replace(ctx, []byte("x"), [32]byte{}, 1))
	if err := new(disk).close(); err != nil {
		t.Fatal("close", err)
	}
	refused("visit", true, withClosedInspection(ctx, root, scope, limits, func(ClosedInspection) error {
		t.Fatal("visited")
		return nil
	}))
	closed, err := acquireClosedInspection(ctx, root, scope, limits)
	refused("closed", closed == nil, err)
	interrupted, err := acquireInterruptedRetirementInspection(ctx, root, scope, limits)
	refused("interrupted", interrupted == nil, err)
	snapshot, err := inspectClosedSnapshot(ctx, root, limits)
	refused("snapshot", snapshot == nil, err)
	preserved, err := acquirePreservationInspection(ctx, root, scope, limits)
	refused("preservation", preserved == nil, err)
}
