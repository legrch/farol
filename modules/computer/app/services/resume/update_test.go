package resume

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/modules/computer/domain/document"
)

// drained is a ready connector's update drain as its owner saw it.
func drained(w *world) CalledOffCommand {
	before := w.document()
	w.RecordDrained(context.Background())
	w.events()
	return CalledOffCommand{WasRunning: true, Before: before, Stopped: w.document()}
}

func (w *world) calledOff(command CalledOffCommand) Outcome {
	w.t.Helper()
	result, err := w.service.CalledOff(context.Background(), command)
	if err != nil {
		w.t.Error(err)
		return ""
	}
	return result.Outcome
}

func TestACalledOffUpdateGivesTheConnectionBackOnce(t *testing.T) {
	w := compose(t, ready())
	command := drained(w)
	w.start = refuses
	if got := w.calledOff(command); got != StartRefused {
		t.Fatal(got)
	}
	// The refused start wrote nothing, and is not sent again.
	if got := w.calledOff(command); got != Skipped {
		t.Fatal(got)
	}
	w.expect("start")
}

func TestACalledOffUpdateRestoresOnlyItsOwnRecord(t *testing.T) {
	unread := document.New(document.Pair{Key: "revision", Value: "one"})
	for name, change := range map[string]func(*world, *CalledOffCommand){
		"not running":   func(_ *world, c *CalledOffCommand) { c.WasRunning = false },
		"a later write": func(w *world, _ *CalledOffCommand) { w.held = revised(w.held) },
		"Quit":          func(w *world, _ *CalledOffCommand) { w.facts.Closed = true },
		"no record":     func(_ *world, c *CalledOffCommand) { c.Stopped = nil },
		"no before":     func(_ *world, c *CalledOffCommand) { c.Before = nil },
		"no settings":   func(w *world, _ *CalledOffCommand) { w.held = nil },
		"unread before": func(_ *world, c *CalledOffCommand) { c.Before = unread },
		"unread record": func(_ *world, c *CalledOffCommand) { c.Stopped = unread },
		"unread now":    func(w *world, _ *CalledOffCommand) { w.held = unread },
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, ready())
			command := drained(w)
			change(w, &command)
			if got := w.calledOff(command); got != Skipped {
				t.Fatal(got)
			}
			w.expect("")
		})
	}
}

// A start that the slot or another change of the authority refused sent nothing:
// it is asked again, until it is made, or an owner's Stop, a write or a Quit
// ends it.
func TestAResumeRefusedForWhatHoldsNowIsAskedAgain(t *testing.T) {
	for _, code := range []connector.Refusal{connector.RefusedRunning, connector.RefusedAuthority} {
		t.Run(string(code), func(t *testing.T) { askedAgain(t, code) })
	}
}

func askedAgain(t *testing.T, code connector.Refusal) {
	busy := func(context.Context) capability.ResumeAnswer {
		return capability.ResumeAnswer{Status: capability.RecordRefused, Code: string(code)}
	}
	for name, given := range map[string]func(*world) Outcome{
		"called off": func(w *world) Outcome { return w.calledOff(drained(w)) },
		"launch":     func(w *world) Outcome { return w.launch() },
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, ready())
			w.start = busy
			if got := given(w); got != Waiting || w.pending() != 1 {
				t.Fatal(got, w.pending())
			}
			w.fire()
			if w.pending() != 1 {
				t.Fatal("given up")
			}
			w.set(func() { w.start = nil })
			w.fire()
			if w.pending() != 0 || !w.State().Running {
				t.Fatal("not started once the slot was free", w.pending())
			}
			w.expect("start wait start wait start")
		})
	}
	for name, ends := range map[string]func(*world){
		"a Stop": func(w *world) {
			_, _ = w.service.Stop(context.Background(), StopCommand{})
			_, _ = w.service.Stopped(context.Background(), StoppedCommand{})
		},
		"a write": func(w *world) { w.write(revised); w.fire() },
		"Quit":    func(w *world) { w.set(func() { w.facts.Closed = true }); w.fire() },
	} {
		t.Run(name, func(t *testing.T) {
			w := compose(t, ready())
			w.start = busy
			if got := w.launch(); got != Waiting {
				t.Fatal(got)
			}
			w.events()
			ends(w)
			if _, err := w.service.Idle(context.Background(), IdleQuery{}); err != nil {
				t.Fatal(err)
			}
			if w.pending() != 0 || strings.Contains(w.events(), "start") {
				t.Fatal("asked again", w.pending())
			}
		})
	}
}
