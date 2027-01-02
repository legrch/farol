package root

import (
	"context"
	"slices"
	"testing"

	sessioncap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
)

func TestSettleClosesTheLogBeforeItEndsTheSession(t *testing.T) {
	c, o, _ := opened(t, newFixture(t).dependencies())
	if err := c.Settle(context.Background(), func() { o.ended = append(o.ended, "log") }); err != nil || !slices.Equal(o.ended, []string{"log", "session"}) {
		t.Fatal(err, o.ended)
	}
}

// A partially composed root can own a log before it has a session.
func TestSettleClosesTheLogWithoutASession(t *testing.T) {
	d := newFixture(t).dependencies()
	d.Sessions = testSessions(func() *sessioncap.Capability[*Parts[methods]] { return nil })
	var none *Capability[methods]
	for name, c := range map[string]*Capability[methods]{
		"no session":   New(d),
		"not composed": none,
	} {
		closed := false
		if err := c.Settle(context.Background(), func() { closed = true }); err != nil || !closed {
			t.Fatal(name, err, closed)
		}
	}
}
