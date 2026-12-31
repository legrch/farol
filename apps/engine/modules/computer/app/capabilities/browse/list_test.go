package browse

import (
	"context"
	"slices"
	"testing"
)

func TestAListingUnderThePublicationAnswersTheFolder(t *testing.T) {
	found, err := over(disk{}).List(context.Background(), scope)
	if err != nil || found.Root.Path != "/root" || !slices.Equal(found.Entries, []string{"a"}) || found.Truncated {
		t.Fatal(found, err)
	}
}
