package registry

import (
	"strconv"
	"testing"
)

func TestLedger(t *testing.T) {
	var l ledger[int]
	first := l.add("0", new(int))
	for i := 1; i < kept; i++ {
		l.add(strconv.Itoa(i), new(int))
	}
	if l.get("0") != first || len(l.order) != kept {
		t.Fatal("forgot too early")
	}
	l.add("more", new(int))
	if l.get("0") != nil || l.get("1") == nil || len(l.held) != kept {
		t.Error("the oldest does not go first")
	}
	// The same ID again is another operation: the first one's end leaves it.
	again := l.add("0", new(int))
	l.drop("0", first)
	if l.get("0") != again {
		t.Error("dropped by a stranger")
	}
	l.drop("0", again)
	if l.get("0") != nil || len(l.order) != len(l.held) {
		t.Error("not dropped")
	}
}
