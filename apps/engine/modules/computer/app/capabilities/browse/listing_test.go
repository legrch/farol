package browse

import (
	"context"
	"slices"
	"testing"
)

// The desktop's listing reads under the lease it brings and asks no publication.
func TestTheListingReadsUnderTheLeaseItBrings(t *testing.T) {
	f := newFixture()
	c := New(Deps{
		Native: f.parts,
		Clock:  f.ticking,
	})
	out, err := c.Listing(context.Background(), f.service.current, "work", ".")
	if err != nil || out.Root != "/work" || !slices.Equal(out.Entries, []string{"file.txt", "folder/"}) || f.currentCalls != 2 {
		t.Fatal(out, err)
	}
}
