package claim

import (
	"testing"
)

func TestConsumeSharesTheClaimSet(t *testing.T) {
	c := newHarness(t).claims
	if err := c.Consume("op"); err != nil {
		t.Fatal(err)
	}
	if err := c.Claim(t.Context(), "op"); err == nil {
		t.Fatal("reused operation")
	}
}
