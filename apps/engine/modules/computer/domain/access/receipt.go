package access

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

func verified(state settings.State, id, build string) bool {
	return state.Verified(id) && state.Step.Verified.BuildID == build &&
		state.Step.Reachable == snapshot.Reachable && !state.Step.OutcomeUnknown
}

// Only older documents without an accessCheck member can inherit the single
// Computer verification. An explicit null means that check was withdrawn.
func checked(d *document.Object, state settings.State, w snapshot.Workspace, build string) bool {
	if w.AccessCheck != nil {
		return folder.Checked(w, state.Computer.Generation, build)
	}
	if w.RootIdentity == nil || !verified(state, w.WorkspaceID, build) {
		return false
	}
	saved := settingsFolder(d, w.WorkspaceID)
	_, present := saved.Member("accessCheck")
	return saved != nil && !present
}

// The check can renew authority by one generation, clear revoked metadata
// or measure an already approved primary checkout for the first time.
func receipt(step Step, before, after *document.Object, build string) bool {
	state, err := settings.Read(after)
	if err != nil {
		return false
	}
	w := state.Folder(step.WorkspaceID)
	was, now := settingsFolder(before, step.WorkspaceID), settingsFolder(after, step.WorkspaceID)
	generation := before.Count("computer.generation")
	next := state.Computer.Generation
	if next != generation && next != generation+1 || step.CheckID == "" || step.CheckID == was.Text("accessCheck.checkId") ||
		w == nil || !folder.Checked(*w, next, build) || w.AccessCheck.CheckID != step.CheckID ||
		step.Kind == "verify" && !verified(state, step.WorkspaceID, build) {
		return false
	}
	if document.Same(was.At("gitMetadata"), now.At("gitMetadata")) {
		return true
	}
	if !was.Flag("gitHistoryApproved") {
		return now.At("gitMetadata") == nil
	}
	return was.At("gitMetadata") == nil && folder.Primary(was.Text("root"), w.GitMetadata)
}

// Compare the saved choices against the existing settings rule for that
// exact edit, including the Git grants it withdraws as a consequence.
func expected(step Step, before *document.Object) (*document.Object, error) {
	return settings.Ruled(func(s settings.State) (settings.Delta, error) {
		switch step.Kind {
		case "access":
			return settings.SetAccess(s, step.WorkspaceID, authority.Access(step.Value))
		case "policy":
			return settings.SetPolicy(s, authority.FilePolicy(step.Value))
		case "commands":
			return settings.SetCommands(s, authority.Commands(step.Value))
		case "git":
			return settings.SetHistory(s, step.WorkspaceID, step.Value == "true")
		}
		return settings.Delta{}, nil
	})(before)
}

func grantsMatch(want, after *document.Object, measured string) bool {
	for _, field := range []string{"computerId", "commands", "filePolicy"} {
		if want.Text("computer."+field) != after.Text("computer."+field) {
			return false
		}
	}
	a, b := folders(want), folders(after)
	if len(a) != len(b) {
		return false
	}
	for i, w := range a {
		next := b[i]
		for _, field := range []string{"workspaceId", "root", "rootIdentity", "excludedPaths", "continuity", "access", "gitHistoryApproved", "gitMetadata"} {
			if field == "gitMetadata" && w.Text("workspaceId") == measured {
				continue
			}
			if !document.Same(w.Get(field), next.Get(field)) {
				return false
			}
		}
	}
	return true
}

// Accept advances a single acknowledged step. A lost acknowledgement is
// handled by the service and must never be supplied to Accept.
func (p *Plan) Accept(step Step, before, after *document.Object) string {
	issued, state := p.Next(before)
	if state != "" {
		return state
	}
	comparable := step
	if step.Kind == "verify" || step.Kind == "check" {
		comparable.CheckID = ""
	}
	if step.Kind == "verify" {
		comparable.Binding = nil
	}
	if issued.Generation != nil && comparable.Generation != nil && *issued.Generation == *comparable.Generation {
		comparable.Generation = issued.Generation
	}
	if issued.Revision != nil && comparable.Revision != nil && *issued.Revision == *comparable.Revision {
		comparable.Revision = issued.Revision
	}
	if issued != comparable {
		return "changed"
	}
	if after != nil && (step.Kind != "commands" || step.CommandGeneration != nil) &&
		before.Count("computer.commandGeneration") != after.Count("computer.commandGeneration") {
		return "changed"
	}
	if after == nil || uncertain(after) {
		return "unknown"
	}
	if !p.request.connected(after) {
		return "changed"
	}

	generation := before.Count("computer.generation")
	if step.Kind == "verify" || step.Kind == "check" {
		// Replay only the acknowledged binding. The ordinary receipt must
		// then account for every change since that generation.
		if binding := step.Binding; binding != nil {
			if binding.WorkspaceID != step.WorkspaceID || binding.CheckID != step.CheckID ||
				binding.VerifiedGeneration != after.Count("computer.generation") {
				return "changed"
			}
			bound, err := settings.Ruled(func(s settings.State) (settings.Delta, error) {
				return settings.Bind(s, settings.BindCommand{
					WorkspaceID:      step.WorkspaceID,
					ExpectedRevision: s.Revision,
					ExpectedRoot:     settingsFolder(before, step.WorkspaceID).Text("root"),
					RootIdentity:     binding.RootIdentity,
				})
			})(before)
			if err != nil || bound.Count("computer.generation") != binding.Generation {
				return "changed"
			}
			before = bound
		}
		if !grantsMatch(before, after, step.WorkspaceID) || !receipt(step, before, after, p.request.BuildID) {
			return "changed"
		}
	} else {
		want, err := expected(step, before)
		if err != nil || !grantsMatch(want, after, "") || after.Count("computer.generation") != want.Count("computer.generation") {
			return "changed"
		}
		// Off and Full are written even where the saved level already says so.
		same := step.Kind == "commands" && step.Value == before.Text("computer.commands")
		if step.Kind != "stop" && step.Kind != "start" && !same && after.Count("computer.generation") != generation+1 {
			return "changed"
		}
	}
	if step.Kind == "start" {
		held, err := settings.Held(after)
		if err != nil || !held.Running(p.request.BuildID) || held.Connector.Runtime.RuntimeGeneration == p.previous ||
			held.Connector.Runtime.RuntimeGeneration == p.request.PreviousRuntime {
			return "failed"
		}
		p.ready, p.owed = false, false
	} else if Live(after) {
		return "failed"
	}
	if len(p.steps) > 0 {
		p.steps = p.steps[1:]
	}
	p.saved = after
	return ""
}
