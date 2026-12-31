package publication

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// AgentFacts is what one publication says to agents, with or without a saved
// route. A host or a model policy that is not saved is the zero value. Grant is
// that of the publication as it was made: a renewal of the approval does not
// move its ExpiresAt.
type AgentFacts struct {
	Grant          Grant
	HostGeneration uint64
	Host           codex.Expected
	// Policy is the saved model policy as it was published.
	Policy []byte
}

// Refusal names why agents get no work under these facts, empty where they are
// fit. Whether one folder may be worked in is the approval peer's to say.
func (f AgentFacts) Refusal() string {
	switch {
	case f.Grant.JournalOnly || f.Grant.Generation == 0:
		return "TASK_UNAVAILABLE"
	case !f.Grant.FullShell:
		return "TASK_FULL_ACCESS_REQUIRED"
	case len(f.Grant.Excluded) != 0 || !slices.ContainsFunc(f.Grant.Workspaces, func(w GrantWorkspace) bool { return w.Access == writeAccess }):
		return "TASK_AGENT_WORKSPACE_UNAVAILABLE"
	}
	return ""
}

// Workspace is the approved workspace an agent may work in at path: the one with
// the longest Root that is the path or contains it by whole names. It has to give
// write access, and no other workspace may have that Root.
func (f AgentFacts) Workspace(path string) (GrantWorkspace, bool) {
	var found GrantWorkspace
	twice := false
	for _, w := range f.Grant.Workspaces {
		if !canonical(path) || !canonical(w.Root) || path != w.Root && !strings.HasPrefix(path, w.Root+"/") {
			continue
		}
		switch {
		case len(w.Root) > len(found.Root):
			found, twice = w, false
		case len(w.Root) == len(found.Root):
			twice = true
		}
	}
	if twice || found.Access != writeAccess {
		return GrantWorkspace{}, false
	}
	return found, true
}
