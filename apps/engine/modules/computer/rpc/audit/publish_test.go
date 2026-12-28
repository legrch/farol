package audit

import (
	"maps"
	"slices"
	"testing"

	"github.com/legrch/farol/pkg/envelope"
)

func TestPublishedIsWhatTheSocketServes(t *testing.T) {
	served := slices.Sorted(maps.Keys(openedWith(t, composed(nil)).Socket(envelope.Method{})))
	if got := slices.Sorted(maps.Keys(Published())); !slices.Equal(got, served) {
		t.Fatal("published and served methods differ", got, served)
	}
	for name, required := range Published() {
		if required != nil {
			t.Error("a log method requires another", name, required)
		}
	}
}
