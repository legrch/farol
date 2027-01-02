package drain

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// closeOrder is the order of a close: how the stop ended is told last.
var closeOrder = []string{
	// History reads are revoked, and local Claude is stopped, while the lifetime
	// is still live.
	"history.revoke", "local.stop", "lifetime.cancel",
	"guide.seal", "local.stop", "connection.close", "guide.close", "settings.retire",
	// The handoff takes no more calls before the publication is withdrawn, and
	// the publication is withdrawn before the end of the handoff is waited for.
	"handoff.settle", "publication.withdraw", "handoff.retire",
	// Chat admissions freeze after the connector and before the results close.
	"connector.shutdown", "chat.freeze", "contexts.seal", "tabs.close", "results.close", "journal.close",
	"tunnel.close", "store.close", "claims.handoff", "claims.session", "claims.mutations",
	"profile.close", "stopped",
}

// Every failed step leaves the later ones to run, and the failures are joined in
// the order of the steps. A second close runs nothing again and tells the same.
func TestCloseRunsEveryStepAndJoinsTheFailuresInCloseOrder(t *testing.T) {
	steps := closeOrder[:len(closeOrder)-1]
	// A failed tunnel would keep the store, which the next test covers.
	want := slices.DeleteFunc(slices.Clone(steps), func(name string) bool { return name == "tunnel.close" })
	// Of the two stops of local Claude only the later one is told.
	early := slices.Index(want, "local.stop")
	want = slices.Delete(want, early, early+1)
	o := failing(want...)
	c := o.capability()
	closed := c.Close()
	if closed == nil || closed.Error() != strings.Join(want, "\n") {
		t.Fatalf("close failures:\n%v", closed)
	}
	o.requireRan(t, closeOrder...)
	if again := c.Close(); again != closed {
		t.Fatal("a second close told another end", again)
	}
	o.requireRan(t, append(slices.Clone(closeOrder), "stopped")...)
	if len(o.told) != 2 || o.told[0] != closed || o.told[1] != closed {
		t.Fatal("told", o.told)
	}
}

func TestCloseKeepsTheStoreWhereTheTunnelsEndIsNotConfirmed(t *testing.T) {
	o := failing("tunnel.close")
	if err := o.capability().Close(); err == nil || err.Error() != "tunnel.close" {
		t.Fatal(err)
	}
	o.requireRan(t, slices.DeleteFunc(slices.Clone(closeOrder), func(name string) bool { return name == "store.close" })...)
}

// The stop of local Claude before the cancel tells nothing: the one after it
// tells how the stop ended.
func TestCloseTellsOnlyTheLaterStopOfLocalClaude(t *testing.T) {
	unconfirmed := errors.New("local connector stop unconfirmed")
	for name, failed := range map[string]int{
		"the early stop": 1,
		"the later stop": 2,
	} {
		t.Run(name, func(t *testing.T) {
			o := failing()
			deps := o.dependencies()
			stops := 0
			var bounded []bool
			deps.Computer = localStop{
				owners: o,
				stop: func(ctx context.Context) error {
					stops++
					_, has := ctx.Deadline()
					bounded = append(bounded, has)
					if stops == failed {
						return unconfirmed
					}
					return nil
				},
			}
			err := New(deps).Close()
			if failed == 1 && err != nil || failed == 2 && !errors.Is(err, unconfirmed) {
				t.Fatal(err)
			}
			if !slices.Equal(bounded, []bool{true, false}) {
				t.Fatal("stops under a bound:", bounded)
			}
		})
	}
}

// A close has no caller to bound it: only the early stop of local Claude and the
// seal of the contexts are bounded.
func TestCloseBoundsTheEarlyStopAndTheSealOfTheContexts(t *testing.T) {
	o := failing()
	if err := o.capability().Close(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.bounds, []time.Duration{5 * time.Second, 30 * time.Second}) {
		t.Fatal("bounds", o.bounds)
	}
	for name, ctx := range o.contexts {
		if _, bounded := ctx.Deadline(); bounded != (name == "contexts.seal") {
			t.Error(name, "bounded:", bounded)
		}
	}
	if o.contexts["contexts.seal"].Err() != context.Canceled {
		t.Error("the bound was not released")
	}
}
