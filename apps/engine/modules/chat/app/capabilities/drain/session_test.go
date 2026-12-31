package drain

import (
	"context"
	"errors"
	"testing"
)

func TestSessionTellsTheFailureOfItsRetirement(t *testing.T) {
	refused := errors.New("refused")
	c := New(Dependencies{Publication: Publication{Freeze: func(context.Context) error { return refused }}})
	if err := c.Session(context.Background()); err != refused {
		t.Fatal(err)
	}
}
