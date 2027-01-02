package discover

import (
	"context"
	"testing"
)

func TestCloseOfAServiceThatDidNothingReturnsAtOnce(t *testing.T) {
	ended, stop := context.WithCancel(context.Background())
	stop()
	s := New(Deps{})
	for range 2 {
		if err := closing(t, s, ended); err != nil {
			t.Fatal(err)
		}
	}
}
