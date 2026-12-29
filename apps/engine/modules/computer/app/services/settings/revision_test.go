package settings

import "testing"

func TestAWriteWhoseReadbackFailedShowsTheFile(t *testing.T) {
	s, w := open(t, verified(t))
	w.loads = 1
	got := change(t, s, ChangeCommand{Edit: narrow})
	outcome(t, got, Unknown, "SETTINGS_WRITE_FAILED")
	if got.Document.Count("revision") != 2 {
		t.Fatal("the reload was not adopted")
	}
}
