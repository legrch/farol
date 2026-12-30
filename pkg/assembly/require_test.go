package assembly

import "testing"

func TestRequireNamesTheFirstAbsentOwner(t *testing.T) {
	ready := Part{Name: "a journal", Present: true}
	if err := Require(ready, Part{Name: "an optional owner", Optional: true}); err != nil {
		t.Fatal(err)
	}
	err := Require(ready, Part{Name: "a reader"}, Part{Name: "a writer"})
	if err == nil || err.Error() != "the engine requires a reader at startup" {
		t.Fatal(err)
	}
}

func TestOptionalPreservesOwnerIdentity(t *testing.T) {
	owner := 17
	if Optional(&owner) != &owner || *Optional[int](nil) != 0 {
		t.Fatal("lost optional owner")
	}
}
