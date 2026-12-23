package check

import "testing"

// Only the call that stored the intent is granted the Send: a repeat and a
// restarted core are not, and the restart takes the check for an unknown outcome.
func TestAnIntentIsGrantedOnce(t *testing.T) {
	directory := private(t)
	h, _ := started(t, directory)
	h.refused("chat.check.intent", key, "refused", failed)
	h.begun()
	if !h.granted() || h.granted() {
		t.Fatal("not granted once")
	}
	again, waiting := started(t, directory)
	if len(waiting) != 1 || waiting[0].ID != one || waiting[0].Result.State != "outcome_unknown" {
		t.Fatal(waiting)
	}
	again.refused("chat.check.intent", key, "refused", failed)
	again.refused("chat.check.finish", ended, "refused", failed)
}
