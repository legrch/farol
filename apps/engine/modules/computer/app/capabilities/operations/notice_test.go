package operations

import (
	"testing"
)

func TestANoticeSaysThatItWroteOne(t *testing.T) {
	s, store, _ := composed(t)
	l, _ := lasting(s)
	if recorded, err := l.Notice(t.Context()); err != nil || !recorded || len(store.entries) != 1 {
		t.Fatal(recorded, err, store.entries)
	}
}
