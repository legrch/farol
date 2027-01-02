package settings

import "testing"

// A hold is handed out once, to the operation that kept it.
func TestAHoldIsTakenOnce(t *testing.T) {
	kept := newLeases()
	first, second := &world{}, &world{}
	kept.keep("first", first)
	kept.keep("second", second)
	if got := kept.take("first"); got != first {
		t.Fatal(got)
	}
	if got := kept.take("first"); got != nil {
		t.Fatal("taken twice", got)
	}
	if got := kept.take("second"); got != second {
		t.Fatal(got)
	}
}
