package publication

import "testing"

func TestAgentFactsRefuseByName(t *testing.T) {
	fit := func() AgentFacts {
		return AgentFacts{Grant: Grant{
			FullShell:  true,
			Generation: 1,
			Workspaces: []GrantWorkspace{{WorkspaceID: "read", Access: "read"}, {WorkspaceID: "work", Access: "write"}},
		}}
	}
	for name, c := range map[string]struct {
		change func(*Grant)
		want   string
	}{
		"fit":          {func(*Grant) {}, ""},
		"journal only": {func(g *Grant) { g.JournalOnly, g.FullShell = true, false }, "TASK_FULL_ACCESS_REQUIRED"},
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

func TestAgentWorkspaceIsTheLongestWholeNameParent(t *testing.T) {
	facts := AgentFacts{Grant: Grant{Workspaces: []GrantWorkspace{
		{WorkspaceID: "home", Root: "/home", Access: "write"},
		{WorkspaceID: "vault", Root: "/home/vault", Access: "read"},
		{WorkspaceID: "deep", Root: "/home/vault/open", Access: "write"},
		{WorkspaceID: "one", Root: "/twice", Access: "write"},
		{WorkspaceID: "two", Root: "/twice", Access: "write"},
		{WorkspaceID: "inner", Root: "/twice/inner", Access: "write"},
		{WorkspaceID: "bad", Root: "", Access: "write"},
	}}}
	for path, want := range map[string]string{
		"/home":                 "home",
		"/home/repo":            "home",
		"/home/a/b":             "home",
		"/home/vaults":          "home",
		"/home/vault":           "",
		"/home/vault/repo":      "",
		"/home/vault/open/repo": "deep",
		"/homework":             "",
		"/Home/repo":            "",
		"/":                     "",
		"/home/../other":        "",
		"/home/repo/":           "",
		"home/repo":             "",
		"":                      "",
		"/twice":                "",
		"/twice/repo":           "",
		"/twice/inner/repo":     "inner",
	} {
		got, ok := facts.Workspace(path)
		if got.WorkspaceID != want || ok != (want != "") {
			t.Error(path, got, ok)
		}
	}
}

func TestReadableWorkspaceNeedsNoWriteAccess(t *testing.T) {
	facts := AgentFacts{Grant: Grant{
		Workspaces: []GrantWorkspace{
			{WorkspaceID: "read", Root: "/a", Access: "read"},
			{WorkspaceID: "write", Root: "/a/b", Access: "write"},
			{WorkspaceID: "none", Root: "/c", Access: ""},
			{WorkspaceID: "excluded", Root: "/d", Access: "read"},
		},
		Excluded: []string{"excluded"},
	}}
	for path, want := range map[string]string{
		"/a/x":   "read",
		"/a/b/x": "write",
		"/c":     "",
		"/d":     "",
		"/e":     "",
	} {
		got, ok := facts.ReadableWorkspace(path)
		if got.WorkspaceID != want || ok != (want != "") {
			t.Error(path, got, ok)
		}
	}
	if _, ok := facts.Workspace("/a/x"); ok {
		t.Error("read access gave work")
	}
}
