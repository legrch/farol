//go:build darwin || linux

package results

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
)

// Every refusal is decided before the store is observed, so a stored reply that
// the exact selection reads must stay invisible to each altered one.
func TestArchiveRefusesUnownedSelectionsBeforeObservation(t *testing.T) {
	_, a, _, _ := archiveFixture(t)
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	list := port.ArchiveListSelection{ProfileID: "profile", OwnerID: "owner"}
	page, err := a.ListStoredReplies(ctx, list)
	if err != nil || len(page.Entries) != 1 {
		t.Fatal("exact list refused", page, err)
	}
	read := port.ArchiveReadSelection{ProfileID: "profile", OwnerID: "owner", Key: page.Entries[0].Key, Digest: page.Entries[0].Digest}
	if _, err := a.ReadStoredReply(ctx, read); err != nil {
		t.Fatal("exact read refused", err)
	}
	var absent *Archive
	for name, tc := range map[string]struct {
		archive *Archive
		ctx     context.Context
		change  func(*port.ArchiveListSelection)
	}{
		"nil archive": {absent, ctx, func(*port.ArchiveListSelection) {}},
		"nil context": {a, nil, func(*port.ArchiveListSelection) {}},
		"cancelled":   {a, cancelled, func(*port.ArchiveListSelection) {}},
		"profile":     {a, ctx, func(s *port.ArchiveListSelection) { s.ProfileID = "other" }},
		"owner":       {a, ctx, func(s *port.ArchiveListSelection) { s.OwnerID = "" }},
		"cursor":      {a, ctx, func(s *port.ArchiveListSelection) { s.After = strings.Repeat("x", 64) }},
	} {
		s := list
		tc.change(&s)
		if out, err := tc.archive.ListStoredReplies(tc.ctx, s); out != nil || err != Invalid {
			t.Error("list admitted:", name, out, err)
		}
	}
	for name, tc := range map[string]struct {
		archive *Archive
		ctx     context.Context
		change  func(*port.ArchiveReadSelection)
	}{
		"nil archive": {absent, ctx, func(*port.ArchiveReadSelection) {}},
		"nil context": {a, nil, func(*port.ArchiveReadSelection) {}},
		"cancelled":   {a, cancelled, func(*port.ArchiveReadSelection) {}},
		"profile":     {a, ctx, func(s *port.ArchiveReadSelection) { s.ProfileID = "other" }},
		"owner":       {a, ctx, func(s *port.ArchiveReadSelection) { s.OwnerID = "" }},
		"key":         {a, ctx, func(s *port.ArchiveReadSelection) { s.Key = "x" }},
		"digest":      {a, ctx, func(s *port.ArchiveReadSelection) { s.Digest = [32]byte{} }},
	} {
		s := read
		tc.change(&s)
		if out, err := tc.archive.ReadStoredReply(tc.ctx, s); out != nil || err != Invalid {
			t.Error("read admitted:", name, out, err)
		}
	}
}
