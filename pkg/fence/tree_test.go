package fence

import (
	"testing"
	"time"
)

func TestTreeStopsOnceThenKillsUntilNothingIsLeft(t *testing.T) {
	start := time.Unix(100, 0)
	at := func(d time.Duration) time.Time { return start.Add(d) }
	var x tree
	if got := x.next(start, false); got != idle {
		t.Fatal("a running command was touched", got)
	}
	x.stop(start)
	x.stop(at(400 * time.Millisecond)) // joins the first
	for _, step := range []struct {
		after time.Duration
		want  verdict
	}{{0, terminate}, {time.Millisecond, idle}, {grace - 1, idle}, {grace, kill}, {grace + 1, kill}, {patience, abandoned}, {patience + 1, kill}, {time.Hour, kill}} {
		if got := x.next(at(step.after), false); got != step.want {
			t.Fatal(step.after, got, step.want)
		}
	}
	if got := x.next(at(time.Hour), true); got != clean {
		t.Fatal("an empty tree is clean", got)
	}
}

func TestTreeEndsWhatAFinishedCommandLeft(t *testing.T) {
	now := time.Unix(100, 0)
	var x tree
	x.end()
	if got := x.next(now, false); got != terminate {
		t.Fatal(got)
	}
	if got := x.next(now.Add(grace), false); got != kill {
		t.Fatal(got)
	}
	if got := (&tree{exited: true}).next(now, true); got != clean {
		t.Fatal(got)
	}
	if !x.left {
		t.Fatal("what the command left was not noted")
	}
	// A stop that comes now stops nothing, and the leftovers end as before.
	if x.stop(now.Add(grace)) || !x.left {
		t.Fatal("a finished command was stopped", x)
	}
	if got := x.next(now.Add(grace), false); got != kill {
		t.Fatal(got)
	}
	if got := x.next(now.Add(patience), false); got != abandoned {
		t.Fatal("a late stop moved the patience", got)
	}
	// What an ordered stop ends was not left by the command.
	stopped := tree{}
	stopped.stop(now)
	stopped.end()
	stopped.next(now, false)
	if stopped.left || !stopped.stop(now) {
		t.Fatal("a stopped command left nothing, and a second stop joins the first")
	}
}

func TestParentOf(t *testing.T) {
	for stat, want := range map[string]int{
		"12 (bash) S 7 12 12 0":     7,
		"12 (a) b (c) S 1 2) R 9 1": 9,
		"12 (x)":                    0,
		"nothing":                   0,
		"12 (x) S y":                0,
	} {
		got, ok := parentOf(stat)
		if got != want || ok != (want != 0) {
			t.Error(stat, got, ok)
		}
	}
}
