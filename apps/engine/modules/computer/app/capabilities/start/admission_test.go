package start

import (
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// A client over nothing served would end as one of unknown outcome: no start,
// the owner's included, reaches it before the change is made again.
func TestNoStartReachesAClientWhileAccessIsWithheld(t *testing.T) {
	for name, command := range map[string]connector.StartIntent{
		"a start":  connector.StartByOwner,
		"a repair": connector.RepairByOwner,
		"a resume": connector.ResumeAtLaunch,
	} {
		w, s := newWorld(t, "stopped")
		w.withheld = true
		outcome := run(t, s, command)
		if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorWithheld) || len(w.opened) != 0 ||
			!slices.Equal(w.calls(), []string{"original-stop"}) {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
	}
}

// A released Stop binds the owner's own start in nothing, and every other one
// entirely: nothing but his click connects over what it left.
func TestOnlyTheOwnersStartConnectsOverAReleasedStop(t *testing.T) {
	for name, command := range map[string]connector.StartIntent{
		"a resume":              connector.ResumeAtLaunch,
		"a resume that repairs": connector.RepairAtLaunch,
	} {
		w, s := newWorld(t, "stopped")
		w.answers["original-stop"] = "released"
		outcome := run(t, s, command)
		if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorStopUnconfirmed) ||
			len(w.opened) != 0 || w.called("forget-stop") {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
	}
	w, s, original := lost(t)
	w.answers["original-stop"] = "released"
	recovered := recovery(t, s, original)
	if recovered.Status == connector.RecordDone || recovered.Code != string(domain.ErrConnectorStopUnconfirmed) || len(w.opened) != 0 || w.called("forget-stop") {
		t.Fatal(recovered.Status, recovered.Code, w.calls())
	}
	w, s = newWorld(t, "stopped")
	w.answers["original-stop"] = "released"
	if outcome := run(t, s, connector.StartByOwner); outcome.Status != connector.RecordDone || !w.called("forget-stop") {
		t.Fatal(outcome.Status, outcome.Code, w.calls())
	}
	w, s = newWorld(t, "stopped")
	if outcome := run(t, s, connector.StartByOwner); outcome.Status != connector.RecordDone || w.called("forget-stop") {
		t.Fatal("nothing was left, and something was given up", w.calls())
	}
	w, s = newWorld(t, "stopped")
	w.answers["original-stop"], w.answers["verify"] = "released", "fail"
	if outcome := run(t, s, connector.StartByOwner); outcome.Status == connector.RecordDone || w.called("forget-stop") {
		t.Fatal("a start that did not connect gave the entry up", w.calls())
	}
}

func TestAHeldStartRequiresWhatItsCallerHolds(t *testing.T) {
	for name, hold := range map[string]func(*world){
		"neither":          func(*world) {},
		"only the slot":    func(w *world) { w.claimed = true },
		"only reservation": func(w *world) { w.reserved = true },
		"a check's slot":   func(w *world) { w.reserved, w.shared = true, true },
		"no owner":         func(w *world) { w.ownerless, w.claimed = true, true },
	} {
		w, s := newWorld(t, "stopped")
		hold(w)
		outcome := run(t, s, connector.StartWithKey)
		if outcome.Status != connector.RecordRefused || outcome.Code != string(domain.ErrConnectorAuthority) || len(w.calls()) != 0 {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
	}
}

// An exhausted limit is a certain refusal: nothing is stopped, sent or written,
// and the next start is a start like any other.
func TestAStartBeyondTheLimitIsRefusedWithNothingTouched(t *testing.T) {
	for name, command := range map[string]connector.StartIntent{
		"a start":  connector.StartByOwner,
		"a resume": connector.ResumeAtLaunch,
	} {
		w, s := newWorld(t, "stopped")
		w.answers["limit"] = "reached"
		outcome := run(t, s, command)
		if outcome.Status != connector.RecordRefused || outcome.Code != capabilityport.CodeStartLimit || outcome.RetryAt != reopens ||
			!slices.Equal(w.calls(), []string{"original-stop"}) {
			t.Fatal(name, outcome.Status, outcome.Code, w.calls())
		}
		delete(w.answers, "limit")
		if outcome = run(t, s, command); outcome.Status != connector.RecordDone {
			t.Fatal(name, "the start after the window:", outcome.Status, outcome.Code)
		}
	}
	w, s, _ := lost(t)
	w.answers["limit"] = "reached"
	outcome := run(t, s, connector.RepairByOwner)
	if outcome.Status != connector.RecordRefused || outcome.Code != capabilityport.CodeStartLimit || !w.running || len(w.orders) != 0 {
		t.Fatal("a repair beyond the limit stopped what runs:", outcome.Status, outcome.Code, w.calls())
	}
	// A recovery stops what it lost first: that is recorded, and the start after
	// it is refused all the same.
	w, s, original := lost(t)
	w.answers["limit"] = "reached"
	recovered := recovery(t, s, original)
	if recovered.Status != connector.RecordRefused || recovered.Code != capabilityport.CodeStartLimit || len(w.opened) != 0 || w.called("runtime:unknown") {
		t.Fatal(recovered.Status, recovered.Code, w.calls())
	}
}

// Over a pending original stop the owner is told what ends it; a start of
// Farol's own is told that a change holds.
func TestAPendingOriginalStopRefusesEveryStart(t *testing.T) {
	for name, row := range map[string]struct {
		command connector.StartIntent
		code    string
	}{
		"the owner's": {connector.StartByOwner, codeStopUnfinished},
		"a repair":    {connector.RepairByOwner, codeStopUnfinished},
		"of a launch": {connector.ResumeAtLaunch, string(domain.ErrConnectorAuthority)},
	} {
		w, s := newWorld(t, "stopped")
		w.answers["original-stop"] = "restricted"
		outcome := run(t, s, row.command)
		if outcome.Status != connector.RecordRefused || outcome.Code != row.code || len(w.opened) != 0 {
			t.Error(name, outcome.Status, outcome.Code, w.calls())
		}
	}
}
