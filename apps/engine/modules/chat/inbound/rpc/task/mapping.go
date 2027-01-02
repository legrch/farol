package task

import (
	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	"github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// facts maps what only the desktop knows.
func facts(in *chat.TaskFacts) task.Facts {
	out := task.Facts{Build: in.GetBuildId()}
	held := in.GetSettings()
	if held == nil {
		return out
	}
	settings := &task.Settings{
		ReviewRequired: held.ReviewRequired,
		Account:        held.GetAccount(),
		AccountBuild:   held.GetAccountBuildId(),
		Generation:     envelope.Decimal(held.ComputerGeneration),
		Verified:       held.GetVerifiedWorkspaceId(),
	}
	if held.VerifiedGeneration != nil {
		settings.VerifiedGeneration = envelope.Decimal(*held.VerifiedGeneration)
	}
	for _, workspace := range held.Workspaces {
		settings.Workspaces = append(settings.Workspaces, task.Workspace{
			ID:         workspace.WorkspaceId,
			Identified: workspace.Identified,
		})
	}
	out.Settings = settings
	return out
}

// PrepareRead and SubmitRead apply the same desktop facts to both read commands.
func PrepareRead(in *chat.TaskFacts, cmd *readsvc.PreparePreviewCommand) {
	cmd.Facts = facts(in)
}

func SubmitRead(in *chat.TaskFacts, cmd *readsvc.SubmitPreviewCommand) {
	cmd.Facts = facts(in)
}

func files(held []task.File) []*chat.TaskFile {
	out := make([]*chat.TaskFile, 0, len(held))
	for _, file := range held {
		out = append(out, &chat.TaskFile{
			Name:       file.Name,
			MimeType:   file.MIME,
			Bytes:      uint64(file.Bytes),
			Sha256:     file.SHA256,
			StagedPath: file.Path,
		})
	}
	return out
}

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}
