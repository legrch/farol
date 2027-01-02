package access

import (
	"context"
	"testing"
)

func TestAnApprovalOnceHeldIsRememberedAfterARevocationAndARestart(t *testing.T) {
	f := fixtureState(t)
	held := func(s *Repo, want bool) {
		t.Helper()
		if got, err := s.HasApproval(context.Background()); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	held(f.store, false)
	approve(t, f)
	held(f.store, true)
	if err := f.store.RevokeApproval(context.Background(), 1); err != nil {
		t.Fatal(err)
	}
	held(restored(t, f), true)
}
