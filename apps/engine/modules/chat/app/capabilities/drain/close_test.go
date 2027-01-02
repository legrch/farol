package drain

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

// closeOrder is the order of a close: how the stop ended is told last.
var closeOrder = []string{
	// History reads are revoked while the lifetime is still live.
	"history.revoke", "lifetime.cancel",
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

// A close has no caller to bound it: only the seal of the contexts is bounded.
func TestCloseBoundsTheSealOfTheContexts(t *testing.T) {
	o := failing()
	if err := o.capability().Close(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(o.bounds, []time.Duration{30 * time.Second}) {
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

// A forgotten step is told among the failures and every other step still runs.
func TestCloseRunsTheOtherStepsWhereOneWasNotGiven(t *testing.T) {
	o := failing()
	deps := o.dependencies()
	deps.Tabs.Close = nil
	if err := New(deps).Close(); err == nil || err.Error() != errUnnamed.Error() {
		t.Fatal(err)
	}
	o.requireRan(t, slices.DeleteFunc(slices.Clone(closeOrder), func(name string) bool { return name == "tabs.close" })...)
}
