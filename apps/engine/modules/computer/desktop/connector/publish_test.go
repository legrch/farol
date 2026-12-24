package connector

import (
	"slices"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestPublishedNamesTheSocketMethodsAndTheWholeProcessSlice(t *testing.T) {
	published := Published()
	if len(published) != 15 {
		t.Fatal("the published set changed", len(published))
	}
	process := []string{"computer.process.start", "computer.process.read", "computer.process.cancel"}
	for name, required := range published {
		want := []string(nil)
		if slices.Contains(process, name) {
			want = process
		}
		if !wire.KnownMethod(name) || !slices.Equal(required, want) {
			t.Error("unknown method or another requirement", name, required)
		}
	}
	// The socket serves what a slot has of this package, and no more.
	for name := range (Session{}).SlotMethods(slotHandle{}) {
		if _, ok := published[name]; !ok {
			t.Error("a slot's method is not published", name)
		}
	}
	for _, name := range []string{"computer.connector.health", "computer.connector.polling", "computer.settings.document.publish"} {
		if _, ok := published[name]; ok {
			t.Error("a method of the host pipe is published", name)
		}
	}
}
