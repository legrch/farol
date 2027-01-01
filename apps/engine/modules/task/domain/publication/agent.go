package publication

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// AgentFacts is what one publication says to agents, with or without a saved
// route. A host or a model policy that is not saved is the zero value. Grant is
// that of the publication as it was made, but for its ExpiresAt: a renewal of
// the approval moves it at the same generation.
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
	case f.Grant.Generation == 0:
		return "TASK_UNAVAILABLE"
	// Commands that are off leave the journal alone, which is no full access too.
	case f.Grant.JournalOnly || !f.Grant.FullShell:
		return "TASK_FULL_ACCESS_REQUIRED"
	case len(f.Grant.Excluded) != 0 || !slices.ContainsFunc(f.Grant.Workspaces, func(w GrantWorkspace) bool { return w.Access == writeAccess }):
		return "TASK_AGENT_WORKSPACE_UNAVAILABLE"
	}
	return ""
}

// Workspace is the approved workspace an agent may work in at path: the one that
// holds it, where that gives write access.
func (f AgentFacts) Workspace(path string) (GrantWorkspace, bool) {
	found, held := f.holding(path)
	if !held || found.Access != writeAccess {
		return GrantWorkspace{}, false
	}
	return found, true
}

// ReadableWorkspace is the approved workspace whose stored work at path may be
// read: the one that holds it, read access being enough, without an excluded
// path in it.
func (f AgentFacts) ReadableWorkspace(path string) (GrantWorkspace, bool) {
	found, held := f.holding(path)
	if !held || found.Access != readAccess && found.Access != writeAccess || slices.Contains(f.Grant.Excluded, found.WorkspaceID) {
		return GrantWorkspace{}, false
	}
	return found, true
}

// holding is the workspace with the longest Root that is the path or contains it
// by whole names. No other workspace may have that Root.
func (f AgentFacts) holding(path string) (GrantWorkspace, bool) {
	var found GrantWorkspace
	twice := false
	for _, w := range f.Grant.Workspaces {
		if !task.CleanAbsolutePath(path) || !task.CleanAbsolutePath(w.Root) || path != w.Root && !strings.HasPrefix(path, w.Root+"/") {
			continue
		}
		switch {
		case len(w.Root) > len(found.Root):
			found, twice = w, false
		case len(w.Root) == len(found.Root):
			twice = true
		}
	}
	if twice || found.Root == "" {
		return GrantWorkspace{}, false
	}
	return found, true
}
