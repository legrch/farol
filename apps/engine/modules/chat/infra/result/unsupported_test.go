//go:build !darwin && !linux

package result

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestUnsupportedPlatformNeverRetainsInspectsOrReads(t *testing.T) {
	ctx, scope := context.Background(), journal.Scope{ProfileID: "profile", BackendGeneration: "backend"}
	refused := func(name string, absent bool, err error, want Code) {
		t.Helper()
		if !absent || !errors.Is(err, want) {
			t.Fatalf("%s: absent=%v %v", name, absent, err)
		}
	}
	root := Root{ProfileID: scope.ProfileID}
	root.Identity.Device, root.Identity.Inode = 1, 2
	limits := Limits{Results: 1, ResultBytes: 1, TotalBytes: 1}
	native, err := NewNative(ctx, ctx, root, scope, limits, "create")
	refused("qualified", native == nil, err, Unavailable)
	native, err = NewNative(ctx, ctx, Root{}, scope, limits, "create")
	refused("unqualified", native == nil, err, Invalid)
	refused("visit", true, withClosedInspection(ctx, root, scope, func(ClosedInspection) error {
		t.Fatal("visited")
		return nil
	}), Unavailable)
	closed, err := acquireClosedInspection(ctx, root, scope)
	refused("closed", closed == nil, err, Unavailable)
	preserved, err := acquirePreservationInspection(ctx, root, scope, limits)
	refused("preservation", preserved == nil, err, Unavailable)
	page, err := new(RetiredArchive).ListStoredReplies(ctx, store.ArchiveListSelection{})
	refused("retired list", page == nil, err, Unavailable)
	reply, err := new(RetiredArchive).ReadStoredReply(ctx, store.ArchiveReadSelection{})
	refused("retired read", reply == nil, err, Unavailable)
	page, err = new(Archive).listArchive(ctx, store.ArchiveListSelection{})
	refused("list", page == nil, err, Unavailable)
	reply, err = new(Archive).readArchive(ctx, store.ArchiveReadSelection{})
	refused("read", reply == nil, err, Unavailable)
}
