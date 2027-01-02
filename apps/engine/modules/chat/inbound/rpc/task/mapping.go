package task

import (
	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// facts maps what only the desktop knows.
func facts(in *chatv1.TaskFacts) task.Facts {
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
func PrepareRead(in *chatv1.TaskFacts, cmd *readsvc.PreparePreviewCommand) {
	cmd.Facts = facts(in)
}

func SubmitRead(in *chatv1.TaskFacts, cmd *readsvc.SubmitPreviewCommand) {
	cmd.Facts = facts(in)
}

func files(held []task.File) []*chatv1.TaskFile {
	out := make([]*chatv1.TaskFile, 0, len(held))
	for _, file := range held {
		out = append(out, &chatv1.TaskFile{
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
