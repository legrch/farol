//go:build darwin || linux

package result

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
)

// Every refusal is decided before the store is observed, so a stored reply that
// the exact selection reads must stay invisible to each altered one.
func TestArchiveRefusesUnownedSelectionsBeforeObservation(t *testing.T) {
	_, a, _, _ := archiveFixture(t)
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	entries, _, err := observedReplies(ctx, a, "owner")
	if err != nil || len(entries) != 1 {
		t.Fatal("exact observation refused", entries, err)
	}
	read := store.ArchiveReadSelection{ProfileID: "profile", OwnerID: "owner", Key: entries[0].Key, Digest: entries[0].Digest}
	if _, err := a.ReadStoredReply(ctx, read); err != nil {
		t.Fatal("exact read refused", err)
	}
	var absent *Archive
	for name, tc := range map[string]struct {
		archive *Archive
		ctx     context.Context
		change  func(*store.ArchiveReadSelection)
	}{
		"nil archive": {absent, ctx, func(*store.ArchiveReadSelection) {}},
		"nil context": {a, nil, func(*store.ArchiveReadSelection) {}},
		"cancelled":   {a, cancelled, func(*store.ArchiveReadSelection) {}},
		"profile":     {a, ctx, func(s *store.ArchiveReadSelection) { s.ProfileID = "other" }},
		"owner":       {a, ctx, func(s *store.ArchiveReadSelection) { s.OwnerID = "" }},
		"key":         {a, ctx, func(s *store.ArchiveReadSelection) { s.Key = "x" }},
		"digest":      {a, ctx, func(s *store.ArchiveReadSelection) { s.Digest = [32]byte{} }},
	} {
		s := read
		tc.change(&s)
		if out, err := tc.archive.ReadStoredReply(tc.ctx, s); out != nil || err != Invalid {
			t.Error("read admitted:", name, out, err)
		}
	}
}
