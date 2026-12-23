package resume

import (
	"context"
	"testing"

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
