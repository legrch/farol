package turn

import (
	"context"
	"testing"
)

func TestFixtureSeesTheRegistryItDrives(t *testing.T) {
	s := newChatFixture(t).ingress
	f := FixtureOf(s)
	h, err := f.Create(context.Background(), "fixture", chatInput(false))
	if err != nil || h == nil || f.Retained() != 1 || f.Claimed() != 1 {
		t.Fatal(h, err, f.Retained(), f.Claimed())
	}
	if owned, err := s.Get(h.HandleId); err != nil || owned.Wire() != *h {
		t.Fatal(err)
	}
	if again, err := f.Create(context.Background(), "fixture", chatInput(false)); again != nil || err == nil || f.Retained() != 1 || f.Claimed() != 1 {
		t.Fatal("claimed operation admitted again", again, err)
	}
}
