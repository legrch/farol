package selection

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/selection"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	wire "github.com/legrch/farol/gen/desktop/v1"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	"github.com/legrch/farol/pkg/envelope"
)

// Selection names what slot is sealed to, for the connector to advertise. It is
// nil without a slot and for one that the wire cannot name: neither is served.
func Selection(slot *app.Slot) *wire.TaskSelectedCodexReadSelection {
	if slot == nil {
		return nil
	}
	selected := named(slot.Published())
	if envelope.ValidateValue("TaskSelectedCodexReadSelection", selected) != nil || selected.Binding.Provider != "codex" {
		return nil
	}
	return &selected
}

func named(p peer.SelectedPublication) wire.TaskSelectedCodexReadSelection {
	root := func(r task.Root) wire.TaskRoot {
		return wire.TaskRoot{Path: r.Path, Device: r.Device, Inode: r.Inode, GitCommonDirectory: r.GitCommonDirectory}
	}
	b := p.Binding
	return wire.TaskSelectedCodexReadSelection{
		Binding: wire.TaskBinding{Provider: string(b.Provider), ProfileId: b.ProfileID, HostId: b.HostID, ProjectId: b.ProjectID, WorkspaceId: b.WorkspaceID,
			Project: root(b.Project), Writer: root(b.Writer), ModelAlias: b.ModelAlias, Model: b.Model, Effort: b.Effort, ConfigDigest: b.ConfigDigest},
		Reference: wire.TaskCodexReadSelection{ThreadId: p.Reference.ThreadID, TurnId: p.Reference.TurnID},
	}
}

func contracted(s wire.TaskSelectedCodexReadSelection) *taskv1.SelectedCodexReadSelection {
	root := func(r wire.TaskRoot) *taskv1.Root {
		return &taskv1.Root{Path: text(r.Path), Device: text(r.Device), Inode: text(r.Inode), GitCommonDirectory: text(r.GitCommonDirectory)}
	}
	b := s.Binding
	return &taskv1.SelectedCodexReadSelection{
		Binding: &taskv1.Binding{Provider: text(b.Provider), ProfileId: text(b.ProfileId), HostId: text(b.HostId), ProjectId: text(b.ProjectId), WorkspaceId: text(b.WorkspaceId),
			Project: root(b.Project), Writer: root(b.Writer), ModelAlias: text(b.ModelAlias), Model: text(b.Model), Effort: text(b.Effort), ConfigDigest: text(b.ConfigDigest)},
		Reference: &taskv1.CodexReadSelection{ThreadId: text(s.Reference.ThreadId), TurnId: text(s.Reference.TurnId)},
	}
}

// text is s with a mark for every byte that is no text: a message holds nothing
// else, and JSON would mark each of them too.
func text(s string) string { return string([]rune(s)) }
