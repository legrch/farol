//go:build darwin || linux

package result

import (
	"context"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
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
	read := repoport.ArchiveReadSelection{
		ProfileID: "profile",
		OwnerID:   "owner",
		Key:       entries[0].Key,
		Digest:    entries[0].Digest,
	}
	if _, err := a.ReadStoredReply(ctx, read); err != nil {
		t.Fatal("exact read refused", err)
	}
	var absent *Archive
	for name, tc := range map[string]struct {
		archive *Archive
		ctx     context.Context
		change  func(*repoport.ArchiveReadSelection)
	}{
		"nil archive": {absent, ctx, func(*repoport.ArchiveReadSelection) {}},
		"nil context": {a, nil, func(*repoport.ArchiveReadSelection) {}},
		"cancelled":   {a, cancelled, func(*repoport.ArchiveReadSelection) {}},
		"profile":     {a, ctx, func(s *repoport.ArchiveReadSelection) { s.ProfileID = "other" }},
		"owner":       {a, ctx, func(s *repoport.ArchiveReadSelection) { s.OwnerID = "" }},
		"key":         {a, ctx, func(s *repoport.ArchiveReadSelection) { s.Key = "x" }},
		"digest":      {a, ctx, func(s *repoport.ArchiveReadSelection) { s.Digest = [32]byte{} }},
	} {
		s := read
		tc.change(&s)
		if out, err := tc.archive.ReadStoredReply(tc.ctx, s); out != nil || err != Invalid {
			t.Error("read admitted:", name, out, err)
		}
	}
}
