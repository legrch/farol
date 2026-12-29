package audit

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestTheOwnersNamesAreCurrentEvenWhenTheFileIsNot(t *testing.T) {
	s, store, _ := composed(t)
	ctx := context.Background()
	store.labels = []audit.Label{{WorkspaceID: "old", Label: "Old"}}
	if got, err := s.Label(ctx, LabelCommand{}); err != nil || len(got.Workspaces) != 1 || got.Workspaces[0] != (Workspace{"old", "Old"}) {
		t.Fatal(got, err)
	}
	store.failSave = true
	got, err := s.Label(ctx, LabelCommand{Set: true, Workspaces: []Workspace{{"new", " N\tame"}}})
	if err != nil || got.Saved || got.Workspaces[0] != (Workspace{"new", " Name"}) {
		t.Fatal(got, err)
	}
	for _, bad := range []LabelCommand{{Set: true, Workspaces: []Workspace{{"bad!", "x"}}}, {Set: true, Workspaces: make([]Workspace, 129)}} {
		if _, err := s.Label(ctx, bad); err == nil {
			t.Error("taken", len(bad.Workspaces))
		}
	}
	if got, _ := s.Label(ctx, LabelCommand{}); got.Workspaces[0].ID != "new" {
		t.Fatal("a refused index replaced the current one")
	}
}
