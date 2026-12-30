package workspacefixture

import (
	"context"
	"testing"

	computerstore "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
)

// A test changes authority inside a call, so the hook has to run for each one.
func TestEveryCountedCallRunsTheHook(t *testing.T) {
	hooks := 0
	native := &Workspace{After: func() { hooks++ }}
	if _, err := native.Inspect(context.Background(), computerstore.ListRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := native.Search(context.Background(), computerstore.SearchRequest{}); err != nil {
		t.Fatal(err)
	}
	if native.Calls != 2 || hooks != 2 {
		t.Fatal("calls and hooks", native.Calls, hooks)
	}
}
