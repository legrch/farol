package authority

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
)

func TestAHoldEndsOnceWithItsReleaseOrItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := open(t)
		var ended []string
		release := func(id string) func() { return func() { ended = append(ended, id) } }
		connection, end := context.WithCancel(t.Context())
		other, leave := context.WithCancel(t.Context())
		defer leave()
		s.keep(connection, "a", release("a"))
		s.keep(connection, "b", release("b"))

		giveBack(t, s, other, "a")
		giveBack(t, s, connection, "none")
		if len(ended) != 0 {
			t.Fatal("released by nobody that holds it", ended)
		}
		giveBack(t, s, connection, "a")
		giveBack(t, s, connection, "a")
		if !slices.Equal(ended, []string{"a"}) {
			t.Fatal(ended)
		}
		end()
		synctest.Wait()
		if !slices.Equal(ended, []string{"a", "b"}) {
			t.Fatal(ended)
		}
		// One taken for a connection that is over is given back at once.
		s.keep(connection, "c", release("c"))
		synctest.Wait()
		if !slices.Equal(ended, []string{"a", "b", "c"}) || len(s.named) != 0 {
			t.Fatal(ended, s.named)
		}
	})
}
