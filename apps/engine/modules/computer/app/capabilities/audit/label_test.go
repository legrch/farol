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
	if got, _, err := s.Label(ctx, false, nil); err != nil || len(got) != 1 || got[0] != (audit.Label{
		WorkspaceID: "old",
		Label:       "Old",
	}) {
		t.Fatal(got, err)
	}
	store.failSave = true
	got, saved, err := s.Label(ctx, true, []audit.Label{{WorkspaceID: "new", Label: " N\tame"}})
	if err != nil || saved || got[0] != (audit.Label{
		WorkspaceID: "new",
		Label:       " Name",
	}) {
		t.Fatal(got, err)
	}
	for _, bad := range [][]audit.Label{{{
		WorkspaceID: "bad!",
		Label:       "x",
	}}, make([]audit.Label, 129)} {
		if _, _, err := s.Label(ctx, true, bad); err == nil {
			t.Error("taken", len(bad))
		}
	}
	if got, _, _ := s.Label(ctx, false, nil); got[0].WorkspaceID != "new" {
		t.Fatal("a refused index replaced the current one")
	}
}
