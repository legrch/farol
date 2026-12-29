package connection

import (
	"context"
	"testing"
)

func TestADesktopThatIsGoneIsToldToTheStarts(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	if _, err := s.Abandon(context.Background(), AbandonCommand{}); err != nil {
		t.Fatal(err)
	}
	expect(t, w, "abandoned")
}
