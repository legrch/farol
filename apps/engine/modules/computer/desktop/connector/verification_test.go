package connector

import "testing"

func TestVerificationOwnerNeedsAnOwner(t *testing.T) {
	c := &Connector{}
	if c.VerificationOwner(nil) != nil || c.VerificationOwner(&Parts{}) != nil {
		t.Fatal("a slot without an owner verified")
	}
}
