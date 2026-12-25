package authority

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
)

func TestAHoldEndsOnceWithItsReleaseOrItsConnection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		holds := NewHolds()
		var ended []string
		release := func(id string) func() { return func() { ended = append(ended, id) } }
		connection, end := context.WithCancel(t.Context())
		other, leave := context.WithCancel(t.Context())
		defer leave()
		holds.Keep(connection, "a", release("a"))
		holds.Keep(connection, "b", release("b"))

		holds.Release(other, "a")
		holds.Release(connection, "none")
		if len(ended) != 0 {
			t.Fatal("released by nobody that holds it", ended)
		}
		holds.Release(connection, "a")
		holds.Release(connection, "a")
		if !slices.Equal(ended, []string{"a"}) {
			t.Fatal(ended)
		}
		end()
		synctest.Wait()
		if !slices.Equal(ended, []string{"a", "b"}) {
			t.Fatal(ended)
		}
		// One taken for a connection that is over is given back at once.
		holds.Keep(connection, "c", release("c"))
		synctest.Wait()
		if !slices.Equal(ended, []string{"a", "b", "c"}) || len(holds.held) != 0 {
			t.Fatal(ended, holds.held)
		}
	})
}
