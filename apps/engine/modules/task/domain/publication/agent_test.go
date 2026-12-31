package publication

import "testing"

func TestAgentFactsRefuseByName(t *testing.T) {
	fit := func() AgentFacts {
		return AgentFacts{Grant: Grant{FullShell: true, Generation: 1,
			Workspaces: []GrantWorkspace{{WorkspaceID: "read", Access: "read"}, {WorkspaceID: "work", Access: "write"}}}}
	}
	for name, c := range map[string]struct {
		change func(*Grant)
		want   string
	}{
		"fit":          {func(*Grant) {}, ""},
		"journal only": {func(g *Grant) { g.JournalOnly, g.FullShell = true, false }, "TASK_UNAVAILABLE"},
		"generation":   {func(g *Grant) { g.Generation = 0 }, "TASK_UNAVAILABLE"},
		"commands":     {func(g *Grant) { g.FullShell = false }, "TASK_FULL_ACCESS_REQUIRED"},
		"exclusion":    {func(g *Grant) { g.Excluded = []string{"read"} }, "TASK_AGENT_WORKSPACE_UNAVAILABLE"},
		"read only":    {func(g *Grant) { g.Workspaces = g.Workspaces[:1] }, "TASK_AGENT_WORKSPACE_UNAVAILABLE"},
		"no folder":    {func(g *Grant) { g.Workspaces = nil }, "TASK_AGENT_WORKSPACE_UNAVAILABLE"},
	} {
		facts := fit()
		c.change(&facts.Grant)
		if got := facts.Refusal(); got != c.want {
			t.Error(name, got)
		}
	}
}
