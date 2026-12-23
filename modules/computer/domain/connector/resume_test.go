package connector

import (
	"slices"
	"testing"
)

func TestShouldResumeAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "resume", func(t *testing.T, input struct {
		Launch Launch     `json:"launch"`
		Saved  Restorable `json:"saved"`
	}) any {
		return map[string]any{"resume": ShouldResume(input.Launch, input.Saved)}
	})
}

func TestRenewalOrderAnswersLikeTheDesktop(t *testing.T) {
	answers(t, "order", func(t *testing.T, input struct {
		Saved   Restorable `json:"saved"`
		BuildID string     `json:"buildId"`
	}) any {
		order, resume := RenewalOrder(input.Saved.Settings, input.BuildID)
		if !resume {
			t.Fatal("an admitted resume was skipped")
		}
		return map[string]any{"order": order}
	})
}

// ShouldResume never admits this, so no row reaches it.
func TestRenewalOrderSkipsFoldersWithoutASelection(t *testing.T) {
	folder := Settings{Computer: Computer{Workspaces: []Workspace{{WorkspaceID: "folder"}}}}
	for _, verified := range []*Verification{nil, {BuildID: "old"}} {
		folder.Computer.Verification = verified
		if order, resume := RenewalOrder(folder, "new"); resume || !slices.Equal(order, nil) {
			t.Fatalf("%v %v", order, resume)
		}
	}
}
