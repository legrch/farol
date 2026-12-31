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
		s.Commanded(ctx, answered)
	}
	s.Supersede()
	expect(t, w, "changing", "answered", "supersede")
}
