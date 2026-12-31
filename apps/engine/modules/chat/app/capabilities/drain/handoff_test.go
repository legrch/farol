package drain

import "testing"

// The end of the handoff alone ends nothing else and is told to each asker.
func TestHandoffEndsTheHandoffAlone(t *testing.T) {
	o := failing("handoff.retire")
	c := o.capability()
	for range 2 {
		if err := c.Handoff(); err == nil || err.Error() != "handoff.retire" {
			t.Fatal(err)
		}
	}
	o.requireRan(t, "handoff.retire", "handoff.retire")
}
