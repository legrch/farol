package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
)

func ready() Facts {
	return Facts{
		Build: "build",
		Settings: &Settings{
			Account:            "digest",
			AccountBuild:       "build",
			Generation:         "3",
			Verified:           "w",
			VerifiedGeneration: "3",
			Workspaces:         []Workspace{{ID: "w", Identified: true}},
		},
	}
}

func TestAPreviewIsAdmittedInTheOrderTheOwnerIsTold(t *testing.T) {
	for _, row := range []struct {
		name   string
		change func(*Facts)
		read   error
		attach error
	}{
		{"ready", func(*Facts) {}, nil, nil},
		{"settings", func(f *Facts) { f.Settings = nil }, domain.ErrSettings, domain.ErrSettings},
		{"review before account", func(f *Facts) { f.Settings.ReviewRequired, f.Settings.Account = true, "" }, domain.ErrTaskReview, domain.ErrTaskReview},
		{"account before workspace", func(f *Facts) { f.Settings.Account, f.Settings.Verified = "", "" }, domain.ErrAccountUnverified, domain.ErrAccountUnverified},
		{"unverified workspace", func(f *Facts) { f.Settings.VerifiedGeneration = "2" }, domain.ErrWorkspaceMissing, nil},
		{"removed workspace", func(f *Facts) { f.Settings.Workspaces = nil }, domain.ErrWorkspaceMissing, nil},
		{"unidentified workspace", func(f *Facts) { f.Settings.Workspaces[0].Identified = false }, domain.ErrWorkspaceUnidentified, nil},
	} {
		facts := ready()
		row.change(&facts)
		if got := Admit(operation.Readonly, "w", facts); got != row.read {
			t.Error(row.name, "readonly", got)
		}
		if got := Admit(operation.Attachment, "", facts); got != row.attach {
			t.Error(row.name, "attachment", got)
		}
	}
}
