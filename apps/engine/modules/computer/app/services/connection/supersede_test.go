package connection

import (
	"context"
	"testing"
)

func TestACommandOfAnotherOwnerIsAnnouncedAndTheOwnerTakesOver(t *testing.T) {
	ctx := context.Background()
	w := &world{}
	s := serve(t, w)
	for _, answered := range []bool{false, true} {
		if _, err := s.Commanded(ctx, CommandedCommand{Answered: answered}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Supersede(ctx, SupersedeCommand{}); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "changing", "answered", "supersede")
}
