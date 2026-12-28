package session

import (
	"context"
	"errors"
	"testing"
)

type verified struct {
	checks int
	err    error
}

func (c *verified) Verify() error { c.checks++; return c.err }

func TestAdmittedNeedsAnOpenLifetimeAndAVerifiedClaim(t *testing.T) {
	held := &verified{}
	s := New(Dependencies{Claim: held})
	admitted := func(closed bool) bool {
		out, err := s.Admitted(context.Background(), AdmittedQuery{Closed: closed})
		if err != nil {
			t.Fatal(err)
		}
		return out.Admitted
	}
	if held.checks != 0 || !admitted(false) || held.checks != 1 {
		t.Fatal("open session", held.checks)
	}
	held.err = errors.New("claim lost")
	if admitted(false) {
		t.Fatal("lost claim admitted")
	}
	held.err = nil
	if admitted(true) || held.checks != 2 {
		t.Fatal("closed lifetime admitted or asked for its claim", held.checks)
	}
}
