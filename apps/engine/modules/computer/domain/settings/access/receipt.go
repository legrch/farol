package access

import (
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

func verified(d *document.Object, id, build string) bool {
	step := d.At("setup.computer")
	return step.Text("verified.workspaceId") == id && step.Text("verified.buildId") == build &&
		step.Count("verified.configRevision") == d.Count("computer.generation") &&
		step.Text("reachable") == "reachable" && !step.Flag("outcomeUnknown")
}

func checked(d, w *document.Object, build string) bool {
	identity := w.At("rootIdentity")
	if identity == nil {
		return false
	}
	if _, present := w.Member("accessCheck"); !present {
		return verified(d, w.Text("workspaceId"), build)
	}
	check := w.At("accessCheck")
	return check != nil && check.Text("buildId") == build && check.Count("computerGeneration") == d.Count("computer.generation") &&
		check.Text("rootIdentity.device") == identity.Text("device") && check.Text("rootIdentity.inode") == identity.Text("inode")
}

// The check can renew authority by one generation, clear revoked metadata
// or measure an already approved primary checkout for the first time.
func receipt(step Step, before, after *document.Object, build string) bool {
	was, now := folder(before, step.WorkspaceID), folder(after, step.WorkspaceID)
	generation := before.Count("computer.generation")
	next := after.Count("computer.generation")
	if next != generation && next != generation+1 || step.CheckID == "" || step.CheckID == was.Text("accessCheck.checkId") ||
		now.Text("accessCheck.checkId") != step.CheckID || !checked(after, now, build) ||
		step.Kind == "verify" && !verified(after, step.WorkspaceID, build) {
		return false
	}
	if document.Same(was.At("gitMetadata"), now.At("gitMetadata")) {
		return true
	}
	if !was.Flag("gitHistoryApproved") {
		return now.At("gitMetadata") == nil
	}
	primary := strings.TrimSuffix(was.Text("root"), "/") + "/.git"
	return was.At("gitMetadata") == nil && now.Text("gitMetadata.gitDirectory") == primary && now.Text("gitMetadata.commonDirectory") == primary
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
	if issued.Generation != nil && comparable.Generation != nil && *issued.Generation == *comparable.Generation {
		comparable.Generation = issued.Generation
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
		if !grantsMatch(before, after, step.WorkspaceID) || !receipt(step, before, after, p.request.BuildID) {
			return "changed"
		}
	} else {
		want, err := expected(step, before)
		if err != nil || !grantsMatch(want, after, "") || after.Count("computer.generation") != want.Count("computer.generation") {
			return "changed"
		}
		sameOff := step.Kind == "commands" && step.Value == "none" && before.Text("computer.commands") == "none"
		if step.Kind != "stop" && step.Kind != "start" && !sameOff && after.Count("computer.generation") != generation+1 {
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
