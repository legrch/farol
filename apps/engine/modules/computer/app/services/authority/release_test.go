package authority

import (
	"context"
	"slices"
	"testing"
	"testing/synctest"
	"time"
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

// A second hold is refused at once and gives nothing to release, and a release
// of the first given twice frees no later one.
func TestTheUpdateHoldAskedForTwiceIsHeldOnce(t *testing.T) {
	u := newUpdating(t)
	first := u.hold(context.Background())
	second := u.hold(context.Background())
	if first.Status != Done || second.Status != Refused || second.Code != "AUTHORITY_CHANGE_IN_PROGRESS" ||
		second.HeldBy != AuthorityChange || second.Running != "" || second.ID != "" {
		t.Fatalf("%v, then %v %v by %v", first.Status, second.Status, second.Code, second.HeldBy)
	}
	u.release("hold-none")
	if !u.taken() {
		t.Fatal("an unknown name released the hold")
	}
	u.release(first.ID)
	third := u.hold(context.Background())
	if third.Status != Done || third.ID == first.ID {
		t.Fatal("after the release:", third.Status, third.Code)
	}
	u.release(first.ID)
	if !u.taken() {
		t.Fatal("a second release of the first hold freed the later one")
	}
	u.release(third.ID)
	if u.taken() {
		t.Fatal("still held")
	}
}

// The hold ends with the connection that took it. Until then no other
// connection gives it back.
func TestTheUpdateHoldEndsWithTheDesktopsConnection(t *testing.T) {
	u := newUpdating(t)
	connection, lose := context.WithCancel(context.Background())
	defer lose()
	held := u.hold(connection)
	if held.Status != Done {
		t.Fatal(held.Status, held.Code)
	}
	u.release(held.ID)
	if !u.taken() {
		t.Fatal("another connection released the hold")
	}
	lose()
	for deadline := time.Now().Add(10 * time.Second); u.taken(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the hold outlived its connection")
		}
	}
	if next := u.hold(context.Background()); next.Status != Done {
		t.Fatal("after the connection:", next.Status, next.Code)
	}
}
