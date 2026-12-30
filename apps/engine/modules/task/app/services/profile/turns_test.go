package profile

import (
	"testing"
)

func TestTurnsListsOnlyIssuedAddresses(t *testing.T) {
	f := newSelectorFixture(t)
	handle, _ := f.completed(t)
	f.onPublish = f.settleNext
	reads, pending := 0, -1
	// The second completed read is the last step before the follow-up is issued.
	f.onRead = func() {
		if reads++; reads == 2 {
			pending = len(f.turns(t))
		}
	}
	out, err := f.follow(handle)
	if err != nil {
		t.Fatal(err)
	}
	if pending != 1 {
		t.Fatal("provisional address observed", pending)
	}
	if turns := f.turns(t); len(turns) != 2 || turns[out.HandleID].Route == nil {
		t.Fatal("issued follow-up not observed", len(turns))
	}
}

// settleNext keeps the follow-up's route answering with the original state.
func (f *selectorFixture) settleNext() {
	f.settle(f.routes[len(f.routes)-1], f.published[len(f.published)-1])
}
