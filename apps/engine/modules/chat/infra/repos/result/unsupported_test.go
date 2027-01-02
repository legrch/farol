//go:build !darwin && !linux

package result

import (
	"context"
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
)

func TestUnsupportedPlatformNeverRetainsInspectsOrReads(t *testing.T) {
	ctx, scope := context.Background(), journal.Scope{
		ProfileID:         "profile",
		BackendGeneration: "backend",
	}
	refused := func(name string, absent bool, err error, want Code) {
		t.Helper()
		if !absent || !errors.Is(err, want) {
			t.Fatalf("%s: absent=%v %v", name, absent, err)
		}
	}
	root := Root{ProfileID: scope.ProfileID}
	root.Identity.Device, root.Identity.Inode = 1, 2
	limits := Limits{
		Results:     1,
		ResultBytes: 1,
		TotalBytes:  1,
	}
	native, err := NewNative(ctx, ctx, root, scope, limits, "create")
	refused("qualified", native == nil, err, Unavailable)
	native, err = NewNative(ctx, ctx, Root{}, scope, limits, "create")
	refused("unqualified", native == nil, err, Invalid)
	page, err := new(RetiredArchive).ListStoredReplies(ctx, repoport.ArchiveListSelection{})
	refused("retired list", page == nil, err, Unavailable)
	reply, err := new(RetiredArchive).ReadStoredReply(ctx, repoport.ArchiveReadSelection{})
	refused("retired read", reply == nil, err, Unavailable)
	unresolved, err := new(Archive).observeArchive(ctx, "owner", nil)
	refused("observe", !unresolved, err, Unavailable)
	reply, err = new(Archive).readArchive(ctx, repoport.ArchiveReadSelection{})
	refused("read", reply == nil, err, Unavailable)
}
