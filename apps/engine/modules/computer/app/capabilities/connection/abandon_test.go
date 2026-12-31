package connection

import (
	"context"
	"testing"
)

func TestADesktopThatIsGoneIsToldToTheStarts(t *testing.T) {
	w := &world{}
	s := serve(t, w)
	s.Abandon(context.Background())
	expect(t, w, "abandoned")
}
