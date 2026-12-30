package settings

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// What the owner hands out is a value: writing into it changes nothing held.
func TestNoConsumerCanWriteIntoTheHeldDocument(t *testing.T) {
	saved, err := document.Parse(verified(t).With("tasks", []any{[]any{"kept"}}))
	if err != nil {
		t.Fatal(err)
	}
	s, w := open(t, saved)
	held := string(document.Compact(w.file))
	shown, err := s.Snapshot(context.Background(), SnapshotQuery{})
	if err != nil {
		t.Fatal(err)
	}
	apply, err := (Changes{Settings: s}).Applied(authority.Change{Kind: "keep", Input: []byte("{}")})
	if err != nil {
		t.Fatal(err)
	}
	result, err := apply(t.Context())
	if err != nil || result.Status != connector.RecordDone {
		t.Fatal(result, err)
	}
	for _, given := range []*document.Object{shown.Document, result.Document} {
		folders := given.List("computer.workspaces")
		folders[0] = document.New()
		given.Keys()[0] = "written"
		member, _ := given.At("computer").Member("workspaces")
		member.([]any)[0] = nil
		tasks := given.Get("tasks").([]any)
		tasks[0].([]any)[0] = "written"
	}
	after, err := s.Snapshot(context.Background(), SnapshotQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if string(document.Compact(after.Document)) != held || string(document.Compact(w.file)) != held {
		t.Fatalf("%s", document.Compact(after.Document))
	}
}
