package profile

import "testing"

func TestFlagsBelongToOneOperation(t *testing.T) {
	flags := New()
	first := flags.NewFlag()
	first.Store(true)
	if !first.Load() || flags.NewFlag().Load() {
		t.Fatal("a launch changed another operation's flag")
	}
}
