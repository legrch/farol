package handoff

import (
	"context"
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

// The admission, then the owner's check, then the known head, all under the
// guard, and only then the read.
func TestOriginReadsOnlyAfterTheAdmissionTheCheckAndTheKnownHead(t *testing.T) {
	s, m, _ := terminated(t)
	next, err := consumeOnce(s, context.Background(), m.head.Record.Publication, consumption())
	if err != nil {
		t.Fatal(err)
	}
	origin := next.origin
	if origin.Scope() != consumption().Next || origin.Anchor().HeadDigest != m.head.Digest {
		t.Fatal("origin lost its consumption", origin.Anchor())
	}
	if (*Origin)(nil).Anchor() != (repoport.HistoryAnchor{}) {
		t.Fatal("an absent origin has an anchor")
	}
	reads := 0
	read := func(store repoport.HandoffHistoryStore) error {
		reads++
		if store != repoport.HandoffHistoryStore(m) || m.guard.TryLock() {
			t.Fatal("read outside the guard or of another store")
		}
		return nil
	}
	admitted := func() error { return nil }
	ctx := context.Background()
	if err := origin.WithCurrent(ctx, admitted, read); err != nil || reads != 1 {
		t.Fatal("current origin refused", err, reads)
	}
	if err := origin.WithCurrent(ctx, admitted, nil); err != nil {
		t.Fatal("check alone refused", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	lost := errors.New("lease revoked")
	if err := origin.WithCurrent(cancelled, func() error { return lost }, read); err != lost {
		t.Fatal("the admission is not asked first", err)
	}
	if err := origin.WithCurrent(cancelled, admitted, read); err != domain.ErrHandoffCancelled {
		t.Fatal("the owner's check precedes the head", err)
	}
	s.knownHead[0]++
	if err := origin.WithCurrent(ctx, admitted, read); err != domain.ErrHandoffRefused || reads != 1 {
		t.Fatal("a later publication kept the origin", err, reads)
	}
}
