package task

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// Facts takes over what only the desktop knows.
func Facts(body wire.ChatTaskFacts) task.Facts {
	out := task.Facts{Build: body.BuildId}
	held := body.Settings
	if held == nil {
		return out
	}
	settings := &task.Settings{
		ReviewRequired: held.ReviewRequired,
		Account:        value(held.Account), AccountBuild: value(held.AccountBuildId),
		Generation: held.ComputerGeneration,
		Verified:   value(held.VerifiedWorkspaceId), VerifiedGeneration: value(held.VerifiedGeneration),
	}
	for _, workspace := range held.Workspaces {
		settings.Workspaces = append(settings.Workspaces, task.Workspace{ID: workspace.WorkspaceId, Identified: workspace.Identified})
	}
	out.Settings = settings
	return out
}

func files(held []task.File) []wire.ChatTaskFile {
	out := make([]wire.ChatTaskFile, 0, len(held))
	for _, file := range held {
		out = append(out, wire.ChatTaskFile{
			Name: file.Name, MimeType: file.MIME, Bytes: desktop.Decimal(uint64(file.Bytes)),
			Sha256: file.SHA256, StagedPath: file.Path,
		})
	}
	return out
}

func value(optional *string) string {
	if optional == nil {
		return ""
	}
	return *optional
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
