package browse

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
)

func TestInspectWritableFlagIsNilUnlessTrue(t *testing.T) {
	var none *InspectResponse
	if none.WritableFlag() != nil || (&InspectResponse{}).WritableFlag() != nil {
		t.Fatal("flag set when not writable")
	}
	if got := (&InspectResponse{WritableByOthers: true}).WritableFlag(); got == nil || !*got {
		t.Fatal("flag missing when writable")
	}
}

func TestInspectCarriesTheGitLayoutOnlyWhenThereIsOne(t *testing.T) {
	for name, found := range map[string]*app.InspectResult{
		"a layout": {GitMetadata: &store.GitMetadata{GitDirectory: "/work/.git", CommonDirectory: "/work/.git"}},
		"none":     {},
	} {
		out, err := New(&answering{inspected: found}).Inspect(context.Background(), InspectRequest{})
		if err != nil {
			t.Fatal(name, err)
		}
		if (out.GitMetadata == nil) != (found.GitMetadata == nil) ||
			out.GitMetadata != nil && *out.GitMetadata != (GitMetadata{"/work/.git", "/work/.git"}) {
			t.Fatal(name, out.GitMetadata)
		}
	}
}

// answering is a browsing service that has inspected already.
type answering struct {
	browser
	inspected *app.InspectResult
}

func (a *answering) Inspect(context.Context, app.InspectQuery) (*app.InspectResult, error) {
	return a.inspected, nil
}
