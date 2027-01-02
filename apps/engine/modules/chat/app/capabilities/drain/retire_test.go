package drain

import (
	"context"
	"strings"
	"testing"
	"time"
)

// retirementOrder is the order of a retirement and of a fresh-session close.
var retirementOrder = []string{
	"handoff.retire", "guide.seal", "local.stop", "connection.close", "guide.close", "settings.stopownwork",
	"publication.freeze", "history.revoke", "delivery.freeze", "processes.drain", "mutations.retire",
	"contexts.seal", "chat.freeze", "chat.retire", "browser.quiesce", "settings.retire",
}

// A failure at each position ends the sequence there. The guide and the
// connection are one position: all three are tried.
func TestRetireEndsAtTheFirstFailedStep(t *testing.T) {
	for at, name := range retirementOrder {
		t.Run(name, func(t *testing.T) {
			want := retirementOrder[:at+1]
			if name == "guide.seal" || name == "local.stop" || name == "connection.close" {
				want = retirementOrder[:5]
			}
			o := failing(name)
			retired, err := o.capability().Retire(context.Background())
			if retired != nil || err == nil || err.Error() != name {
				t.Error("answer", retired, err)
			}
			o.requireRan(t, want...)
		})
	}
}

// A refused retirement leaves Chat admissions frozen: nothing undoes the freeze
// that ran before it.
func TestRefusedRetirementLeavesChatAdmissionsFrozen(t *testing.T) {
	o := failing("chat.retire")
	if _, err := o.capability().Retire(context.Background()); err == nil {
		t.Fatal("retirement was not refused")
	}
	o.requireRan(t, retirementOrder[:14]...)
}

type callerKey struct{}

// The handoff and what Farol does by itself are ended without the caller's
// bound; every later step is under it, the seal of the contexts included.
func TestRetireReturnsTheCleanRetirement(t *testing.T) {
	o := failing()
	ctx := context.WithValue(context.Background(), callerKey{}, true)
	retired, err := o.capability().Retire(ctx)
	if retired != (cleanRetirement{}) || err != nil {
		t.Fatal("answer", retired, err)
	}
	o.requireRan(t, retirementOrder...)
	for at, name := range retirementOrder {
		if got := o.contexts[name].Value(callerKey{}) != nil; got != (at >= 6) {
			t.Error(name, "under the caller:", got)
		}
	}
	if len(o.bounds) != 0 {
		t.Error("a retirement set its own bound", o.bounds)
	}
}

func TestRetireJoinsTheFailuresOfTheGuideAndTheConnection(t *testing.T) {
	o := failing("guide.seal", "local.stop", "connection.close", "guide.close")
	_, err := o.capability().Retire(context.Background())
	if want := strings.Join([]string{"guide.seal", "local.stop", "connection.close", "guide.close"}, "\n"); err == nil || err.Error() != want {
		t.Fatal(err)
	}
	o.requireRan(t, retirementOrder[:5]...)
}

// An unknown opening of the handoff leaves its end unknown: neither a prepare,
// which retires, nor an acknowledgement, which ends the handoff, gets past it.
func TestAnUnknownOpeningBlocksPrepareAndAcknowledgement(t *testing.T) {
	o := failing("handoff.retire")
	c := o.capability()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := c.Retire(ctx); err == nil {
		t.Fatal("prepare passed an unknown end")
	}
	if err := c.Handoff(); err == nil {
		t.Fatal("acknowledgement passed an unknown end")
	}
	o.requireRan(t, "handoff.retire", "handoff.retire")
}

// A forgotten step ends a retirement where it stands.
func TestRetireStopsAtAStepThatWasNotGiven(t *testing.T) {
	for name, row := range map[string]struct {
		forget func(*Deps)
		ran    int
	}{
		"processes.drain": {func(d *Deps) { d.Processes.Drain = nil }, 9},
		"chat.retire":     {func(d *Deps) { d.Chat.Retire = nil }, 13},
	} {
		t.Run(name, func(t *testing.T) {
			o := failing()
			deps := o.dependencies()
			row.forget(&deps)
			if retired, err := New(deps).Retire(context.Background()); retired != nil || err != errUnnamed {
				t.Fatal("answer", retired, err)
			}
			o.requireRan(t, retirementOrder[:row.ran]...)
		})
	}
}
