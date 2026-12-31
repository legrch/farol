package settings

import "testing"

func TestNothingIsOwedOverAPublishedApproval(t *testing.T) {
	s, w := open(t, verified(t))
	if s.Owed(t.Context()) || w.order() != "" {
		t.Fatal("something is owed", w.order())
	}
}

// An approval that a read could not publish stays owed until it can be.
func TestAnUnpublishedApprovalIsOwed(t *testing.T) {
	s, w := open(t, verified(t))
	unreadBack(t, s, w, 2)
	w.loads = 1
	if !s.Owed(t.Context()) {
		t.Fatal("nothing is owed over a file that cannot be read")
	}
	if s.Owed(t.Context()) || !w.served {
		t.Fatal("the approval was not published", w.order())
	}
}
