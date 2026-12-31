package workspacefixture

import (
	"context"
	"testing"

	computerclient "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// A test changes authority inside a call, so the hook has to run for each one.
func TestEveryCountedCallRunsTheHook(t *testing.T) {
	hooks := 0
	native := &Workspace{After: func() { hooks++ }}
	if _, err := native.Inspect(context.Background(), computerclient.ListRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := native.Search(context.Background(), computerclient.SearchRequest{}); err != nil {
		t.Fatal(err)
	}
	if native.Calls != 2 || hooks != 2 {
		t.Fatal("calls and hooks", native.Calls, hooks)
	}
}
