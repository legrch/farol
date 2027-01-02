package task

import "testing"

func TestMatchesUsesOnlyRequestedSelection(t *testing.T) {
	b := Binding{
		Provider:    Codex,
		ProjectID:   "project",
		WorkspaceID: "workspace",
		ModelAlias:  "alias",
		Effort:      "high",
		Model:       "installed",
	}
	s := Selection{Codex, "project", "workspace", "alias", "high"}
	if !b.Matches(s) {
		t.Fatal("installed model changed selection")
	}
	for _, edit := range []func(*Selection){
		func(s *Selection) { s.Provider = Claude },
		func(s *Selection) { s.ProjectID = "other" },
		func(s *Selection) { s.WorkspaceID = "other" },
		func(s *Selection) { s.ModelAlias = "other" },
		func(s *Selection) { s.Effort = "" },
	} {
		other := s
		edit(&other)
		if b.Matches(other) {
			t.Fatal(other)
		}
	}
}
