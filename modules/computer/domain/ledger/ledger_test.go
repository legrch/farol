package ledger

import (
	"errors"
	"testing"
)

func TestFullAtCapacity(t *testing.T) {
	for _, test := range []struct {
		size int
		full bool
	}{{0, false}, {Capacity - 1, false}, {Capacity, true}, {Capacity + 1, true}} {
		if Full(test.size) != test.full {
			t.Fatal(test.size)
		}
	}
	if Capacity != 4096 {
		t.Fatal("ceiling changed", Capacity)
	}
}

func TestPhaseOfFlags(t *testing.T) {
	for _, test := range []struct {
		pending, settled bool
		want             Phase
	}{
		{true, false, Pending},
		{true, true, Pending},
		{false, true, Settled},
		{false, false, Unsettled},
	} {
		if got := PhaseOf(test.pending, test.settled); got != test.want {
			t.Fatal(test.pending, test.settled, got)
		}
	}
}

func TestOutcomePhaseIsTerminal(t *testing.T) {
	failure := errors.New("refused")
	if (Outcome{Failure: failure, Settled: true}).Phase() != Settled || (Outcome{}).Phase() != Unsettled {
		t.Fatal("outcome phase")
	}
	if (Outcome{Failure: failure}).Phase() == Pending || (Outcome{Settled: true}).Phase() == Pending {
		t.Fatal("an outcome left the attempt pending")
	}
}

func TestRests(t *testing.T) {
	published := Process{Result: true, Service: true, Published: true, Released: true}
	with := func(edit func(*Process)) Entry {
		p := published
		edit(&p)
		return Entry{Phase: Settled, Process: &p}
	}
	for name, test := range map[string]struct {
		entry Entry
		want  bool
	}{
		"settled file":      {Entry{Phase: Settled}, true},
		"refused":           {Entry{Phase: Settled, Failed: true}, true},
		"repeat":            {Entry{Phase: Settled, Earlier: true}, true},
		"missing":           {Entry{Missing: true, Phase: Settled}, false},
		"pending":           {Entry{Phase: Pending}, false},
		"unsettled":         {Entry{Phase: Unsettled}, false},
		"scratch":           {Entry{Phase: Settled, Scratch: true}, false},
		"edit":              {Entry{Phase: Settled, Edit: &Edit{}}, false},
		"released process":  {with(func(*Process) {}), true},
		"never started":     {Entry{Phase: Settled, Process: &Process{}}, true},
		"unwritten process": {Entry{Phase: Settled, Process: &Process{Service: true}}, false},
		"unpublished":       {with(func(p *Process) { p.Published = false }), false},
		"output in memory":  {with(func(p *Process) { p.Released = false }), false},
		"busy":              {with(func(p *Process) { p.Busy = true }), false},
		"unknown":           {with(func(p *Process) { p.Unknown = true }), false},
	} {
		if got := Rests(test.entry); got != test.want {
			t.Error(name, got)
		}
	}
}
