//go:build darwin || linux

package filesystem

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

func TestGitMetadataWithoutHistoryApproval(t *testing.T) {
	_, root := row(t, "primary checkout with history approval")
	got, err := (&Client{}).GitMetadata(context.Background(), clientport.GitMetadataParams{
		Measured:        root,
		HistoryApproved: false,
	})
	if got != nil || err != nil {
		t.Fatal(got, err)
	}
}
