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
