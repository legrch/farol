package audit

import (
	"maps"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestPublishedIsWhatTheSocketServes(t *testing.T) {
	served := slices.Sorted(maps.Keys(openedWith(t, composed(&memory{})).SocketFor(identity.ChatGPT, nil)))
	if got := slices.Sorted(maps.Keys(Published())); !slices.Equal(got, served) {
		t.Fatal("published and served methods differ", got, served)
	}
	for name, required := range Published() {
		if required != nil {
			t.Error("a log method requires another", name, required)
		}
	}
}
