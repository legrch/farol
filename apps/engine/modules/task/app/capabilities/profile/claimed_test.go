package profile

import (
	"testing"
)

// A claim is seen only while its call holds it.
func TestClaimedIsOnlyOfAHeldOperation(t *testing.T) {
	f := newHandoffFixture(t)
	release := f.claim(t, "operation")
	if !f.profile.Claimed("operation") {
		t.Fatal("a held operation is not seen")
	}
	release()
	if f.profile.Claimed("operation") {
		t.Fatal("a released operation is still held")
	}
}
