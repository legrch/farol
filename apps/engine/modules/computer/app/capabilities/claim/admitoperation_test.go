package claim

import (
	"testing"
)

func TestAdmissionClaimsOneID(t *testing.T) {
	h := newHarness(t)
	ok, err := h.claims.AdmitOperation("admit")
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	if err = h.claims.Claim(t.Context(), "admit"); err == nil {
		t.Fatal("operation was recorded twice")
	}
}
