package task

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	chatv1 "github.com/legrch/farol/gen/chat/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Facts takes over what only the desktop knows, for an adapter that has them as
// the wire spells them.
func Facts(body wire.ChatTaskFacts) task.Facts { return facts(stated(body)) }

// stated is the facts of the wire in the contract.
func stated(body wire.ChatTaskFacts) *chatv1.TaskFacts {
	out := &chatv1.TaskFacts{BuildId: body.BuildId}
	held := body.Settings
	if held == nil {
		return out
	}
	settings := &chatv1.TaskSettings{
		ReviewRequired: held.ReviewRequired,
		Account:        held.Account, AccountBuildId: held.AccountBuildId,
		ComputerGeneration:  envelope.Uint(held.ComputerGeneration),
		VerifiedWorkspaceId: held.VerifiedWorkspaceId,
	}
	if held.VerifiedGeneration != nil {
		generation := envelope.Uint(*held.VerifiedGeneration)
		settings.VerifiedGeneration = &generation
	}
	for _, workspace := range held.Workspaces {
		settings.Workspaces = append(settings.Workspaces, &chatv1.TaskWorkspace{WorkspaceId: workspace.WorkspaceId, Identified: workspace.Identified})
	}
	out.Settings = settings
	return out
}

// facts is what the owner judges by.
func facts(in *chatv1.TaskFacts) task.Facts {
	out := task.Facts{Build: in.GetBuildId()}
	held := in.GetSettings()
	if held == nil {
		return out
	}
	settings := &task.Settings{
		ReviewRequired: held.ReviewRequired,
		Account:        held.GetAccount(), AccountBuild: held.GetAccountBuildId(),
		Generation: envelope.Decimal(held.ComputerGeneration),
		Verified:   held.GetVerifiedWorkspaceId(),
	}
	if held.VerifiedGeneration != nil {
		settings.VerifiedGeneration = envelope.Decimal(*held.VerifiedGeneration)
	}
	for _, workspace := range held.Workspaces {
		settings.Workspaces = append(settings.Workspaces, task.Workspace{ID: workspace.WorkspaceId, Identified: workspace.Identified})
	}
	out.Settings = settings
	return out
}

func files(held []task.File) []*chatv1.TaskFile {
	out := make([]*chatv1.TaskFile, 0, len(held))
	for _, file := range held {
		out = append(out, &chatv1.TaskFile{
			Name: file.Name, MimeType: file.MIME, Bytes: uint64(file.Bytes),
			Sha256: file.SHA256, StagedPath: file.Path,
		})
	}
	return out
}

// shownFiles is the files as the wire spells them: a list also where it is empty.
func shownFiles(held []*chatv1.TaskFile) []wire.ChatTaskFile {
	out := make([]wire.ChatTaskFile, 0, len(held))
	for _, file := range held {
		out = append(out, wire.ChatTaskFile{
			Name: file.GetName(), MimeType: file.GetMimeType(), Bytes: envelope.Decimal(file.GetBytes()),
			Sha256: file.GetSha256(), StagedPath: file.GetStagedPath(),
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
