package browse

import (
	"context"
	"slices"
	"testing"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// The desktop's listing reads under the lease it brings and asks no publication.
func TestTheListingReadsUnderTheLeaseItBrings(t *testing.T) {
	f := newFixture()
	c := New(Deps{
		Native: nativeFoldersStub(f.parts),
		Clock:  currentClockStub(f.ticking),
	})
	out, err := c.Listing(context.Background(), capabilityport.ListingParams{
		Lease:        f.service.current,
		WorkspaceID:  "work",
		RelativePath: ".",
	})
	if err != nil || out.Root != "/work" || !slices.Equal(out.Entries, []string{"file.txt", "folder/"}) || f.currentCalls != 2 {
		t.Fatal(out, err)
	}
}
