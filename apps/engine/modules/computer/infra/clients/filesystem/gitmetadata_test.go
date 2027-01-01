//go:build darwin || linux

package filesystem

import (
	"context"
	"testing"
)

func TestGitMetadataWithoutHistoryApproval(t *testing.T) {
	_, root := row(t, "primary checkout with history approval")
	got, err := (&Client{}).GitMetadata(context.Background(), root, false)
	if got != nil || err != nil {
		t.Fatal(got, err)
	}
}
