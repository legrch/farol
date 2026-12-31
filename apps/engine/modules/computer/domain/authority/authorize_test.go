package authority

import (
	"testing"
	"time"
)

func TestActionBoundariesAndCurrentRevocation(t *testing.T) {
	cases := []struct {
		name, code, source string
		change             func(*Participant, *Approval, *Action)
	}{
		{"owner", "AUTHORITY_OWNER_MISMATCH", "task-grant", func(p *Participant, a *Approval, x *Action) { x.OwnerID = "foreign" }},
		{"session", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *Participant, a *Approval, x *Action) { x.SessionID = "foreign" }},
		{"task", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *Participant, a *Approval, x *Action) { x.TaskID = "foreign" }},
		{"epoch", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *Participant, a *Approval, x *Action) { x.TaskEpoch++ }},
		{"policy owner", "AUTHORITY_OWNER_MISMATCH", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.OwnerID = "foreign" }},
		{"computer", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.ComputerID = "foreign" }},
		{"computer generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.Generation++ }},
		{"grant expiration", "AUTHORITY_EXPIRED", "task-grant", func(p *Participant, a *Approval, x *Action) { p.Grant.ExpiresAt = now.Add(-time.Second) }},
		{"approval expiration", "AUTHORITY_EXPIRED", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.ExpiresAt = now.Add(-time.Second) }},
		{"revoked capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.Capabilities = nil }},
		{"revoked root", "AUTHORITY_PATH_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.Workspaces = nil }},
		{"revoked network", "AUTHORITY_NETWORK_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) {
			p.Grant.Commands, p.Grant.Network = FullCommands, ApprovedNetwork
			x.Operation.Kind = NetworkUse
		}},
		{"task network", "AUTHORITY_NETWORK_DENIED", "task-grant", func(p *Participant, a *Approval, x *Action) {
			p.Grant.Network = NoNetwork
			x.Operation.Kind = NetworkUse
		}},
		{"verification commands", "AUTHORITY_COMMAND_DENIED", "task-grant", func(p *Participant, a *Approval, x *Action) { p.Grant.Commands = NoCommands; x.Operation.Kind = Verify }},
		{"shell commands", "AUTHORITY_COMMAND_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) {
			a.Commands = VerificationCommands
			x.Operation.Kind = Shell
		}},
		{"write ownership", "AUTHORITY_MUTATION_OWNERSHIP_DENIED", "role", func(p *Participant, a *Approval, x *Action) {
			p.MutationOwnership = NoOwnership
			x.Operation.Kind = Write
		}},
		{"shell ownership", "AUTHORITY_MUTATION_OWNERSHIP_DENIED", "role", func(p *Participant, a *Approval, x *Action) {
			p.MutationOwnership = NoOwnership
			x.Operation.Kind = Shell
			x.Operation.Write = true
		}},
		{"write access", "AUTHORITY_PATH_DENIED", "task-grant", func(p *Participant, a *Approval, x *Action) {
			p.Grant.Workspaces[0].Access = ReadAccess
			x.Operation.Kind = Write
		}},
		{"policy exclusion", "AUTHORITY_PATH_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) {
			a.ExcludedPaths = []Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
			x.Operation.Path = "/work/PRIVATE/a"
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			a, _, p := fixtures(t)
			x := action(p, Read, "/work/a")
			test.change(&p, &a, &x)
			failure(t, AuthorizeComputer(p, a, x, now), test.code, test.source)
		})
	}
	a, _, p := fixtures(t)
	if err := AuthorizeComputer(p, a, action(p, Read, "/work/unknown-related"), p.Grant.ExpiresAt); err != nil {
		t.Fatalf("expiry boundary should remain inclusive: %v", err)
	}
	host := NativeHost{OwnerID: p.Grant.OwnerID, TaskID: p.Grant.TaskID, TaskEpoch: p.Grant.TaskEpoch, Policy: clonePolicy(p.Grant.Policy)}
	host.Capabilities = []Capability{Read}
	failure(t, AuthorizeNativeHost(p, host, action(p, Write, "/work/a"), now), "AUTHORITY_CAPABILITY_DENIED", "native-host")
	host.TaskEpoch++
	failure(t, AuthorizeNativeHost(p, host, action(p, Read, "/work/a"), now), "AUTHORITY_TASK_MISMATCH", "native-host")
}

func TestFullShellWithoutFolders(t *testing.T) {
	a, _, p := fixtures(t)
	a.Commands, p.Grant.Commands = FullCommands, FullCommands
	a.Network, p.Grant.Network = ApprovedNetwork, ApprovedNetwork
	a.Workspaces, p.Grant.Workspaces = nil, nil
	call := action(p, Shell, "")
	if err := AuthorizeComputer(p, a, call, now); err != nil {
		t.Fatal(err)
	}
	if AuthorizeComputer(p, a, action(p, Read, "/work"), now) == nil {
		t.Fatal("file outside grant")
	}
	host := NativeHost{OwnerID: p.Grant.OwnerID, TaskID: p.Grant.TaskID, TaskEpoch: p.Grant.TaskEpoch, Policy: p.Grant.Policy}
	host.Commands = WorkspaceCommands
	if AuthorizeNativeHost(p, host, call, now) == nil {
		t.Fatal("restricted host under full grant")
	}
	a.Commands = WorkspaceCommands
	if AuthorizeComputer(p, a, call, now) == nil {
		t.Fatal("withdrawn full command")
	}
	p.MutationOwnership = NoOwnership
	if AuthorizeTask(p, call, now) == nil {
		t.Fatal("full shell without mutation ownership")
	}
}

func TestAgentWorkUsesTheParticipantAndTheCurrentFolder(t *testing.T) {
	a, _, p := fixtures(t)
	w := &a.Workspaces[0]
	w.GitHistoryApproved = true
	w.GitMetadata = &GitMetadata{CommonDirectory: "/work/.git"}
	check := func(allowed, write, excluded bool) {
		t.Helper()
		got := AgentWork(p, a, "work", "/work", now)
		if got.Allowed() != allowed || (got.Access == WriteAccess) != write || got.Excluded != excluded || got.Commands != p.Grant.Commands {
			t.Fatal(got)
		}
	}
	check(false, true, false)
	w.ShellVerified = true
	check(false, true, false)
	for _, mode := range []Commands{NoCommands, VerificationCommands} {
		p.Grant.Commands = mode
		check(false, true, false)
	}
	a.Commands, p.Grant.Commands = FullCommands, FullCommands
	w.ShellVerified = false
	check(false, true, false)
	a.Network, p.Grant.Network = ApprovedNetwork, ApprovedNetwork
	check(true, true, false)
	p.MutationOwnership = NoOwnership
	check(false, false, false)
	p.MutationOwnership = TaskOwnership
	p.Grant.ExcludedPaths = []Exclusion{{WorkspaceID: "other", Path: "/other/customers"}}
	check(false, true, false)
	p.Grant.ExcludedPaths[0].Path = "/WORK/customers"
	check(false, true, true)
	p.Grant.ExcludedPaths = nil
	p.Grant.Workspaces[0].Paths = []string{"/work/file"}
	check(false, false, false)
	p.Grant.Workspaces[0].Paths = nil
	p.Grant.Workspaces[0].Access = ReadAccess
	check(true, false, false)
	p.Grant.ExcludedPaths = []Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
	check(false, false, true)
	p.Grant.ExcludedPaths = nil
	a.ExcludedPaths = []Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
	check(false, false, true)
	a.ExcludedPaths = nil
	p.Grant.Workspaces[0].Mode = Exact
	check(false, false, false)
	p.Grant.Workspaces[0].Mode = Subtree
	p.Grant.OwnerID = "other"
	check(false, false, false)
	p.Grant.OwnerID = a.OwnerID
	check(true, false, false)
	p.Grant.Capabilities = []Capability{Read}
	check(false, false, false)
	if got := AgentWork(p, a, "work", "/another", now); got.Allowed() {
		t.Fatal(got)
	}
}

func TestAgentWorkWithoutCommandsOnlyReadsTheApprovedFolder(t *testing.T) {
	a, _, p := fixtures(t)
	a.Commands, p.Grant.Commands = NoCommands, NoCommands
	w := &a.Workspaces[0]
	w.GitHistoryApproved = false
	w.GitMetadata = &GitMetadata{CommonDirectory: "/work/.git"}
	if got := AgentWork(p, a, "work", "/work", now); got.Allowed() || got.Access != ReadAccess {
		t.Fatal(got)
	}
	p.Grant.OwnerID = "another"
	if got := AgentWork(p, a, "work", "/work", now); got.Access != "" {
		t.Fatal(got)
	}
}

func TestFullGrantCannotStartOrRenewAfterCommandsNarrow(t *testing.T) {
	a, admission, _ := fixtures(t)
	a.Commands, a.Network = FullCommands, ApprovedNetwork
	admission.Commands, admission.Network = a.Commands, a.Network
	a.Workspaces[0].GitHistoryApproved = true
	a.Workspaces[0].GitMetadata = &GitMetadata{CommonDirectory: "/work/.git"}
	grant, err := Derive(a, admission, now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := Create(*grant, ParticipantAdmission{ParticipantID: "main", Role: Main, MutationOwnership: TaskOwnership})
	if err != nil {
		t.Fatal(err)
	}
	shell, network := action(*p, Shell, "/work/a"), action(*p, NetworkUse, "")
	if AuthorizeComputer(*p, a, shell, now) != nil || AuthorizeComputer(*p, a, network, now) != nil || !AgentWork(*p, a, "work", "/work", now).Allowed() {
		t.Fatal("full grant was never live")
	}
	a.Commands, a.Network = WorkspaceCommands, NoNetwork
	failure(t, AuthorizeComputer(*p, a, shell, now), "AUTHORITY_COMMAND_DENIED", "computer-policy")
	failure(t, AuthorizeComputer(*p, a, network, now), "AUTHORITY_NETWORK_DENIED", "computer-policy")
	if AgentWork(*p, a, "work", "/work", now).Allowed() {
		t.Fatal("agent retained full shell")
	}
	if renewed, err := Reissue(a, admission, now, TaskGrantLifetime); renewed != nil || err == nil {
		t.Fatal("full grant was renewed", renewed, err)
	}
}

func TestAgentWorkBelowTheApprovedFolder(t *testing.T) {
	roots := []struct {
		root         string
		equal, below bool
	}{
		{root: "/work", equal: true},
		{root: "/work/repo", below: true},
		{root: "/work/a/b", below: true},
		{root: "/workshop"},
		{root: "/WORK/repo"},
		{root: "/"},
		{root: "/work/../other"},
		{root: "/work/repo/.."},
		{root: "/work/"},
		{root: "work/repo"},
		{root: ""},
		{root: "/other"},
	}
	modes := []Commands{NoCommands, VerificationCommands, WorkspaceCommands, FullCommands}
	// Each change takes away what both rules need.
	lost := map[string]func(*Participant, *Approval){
		"approval expiry": func(_ *Participant, a *Approval) { a.ExpiresAt = now },
		"grant expiry":    func(p *Participant, _ *Approval) { p.Grant.ExpiresAt = now },
		"owner":           func(p *Participant, _ *Approval) { p.Grant.OwnerID = "other" },
		"computer":        func(p *Participant, _ *Approval) { p.Grant.ComputerID = "other" },
		"generation":      func(p *Participant, _ *Approval) { p.Grant.ComputerGeneration++ },
		"file policy":     func(p *Participant, _ *Approval) { p.Grant.FilePolicy = RootScopedFiles },
		"scope root":      func(p *Participant, _ *Approval) { p.Grant.Workspaces[0].Root = "/work/repo" },
		"scope mode":      func(p *Participant, _ *Approval) { p.Grant.Workspaces[0].Mode = Exact },
		"scope paths":     func(p *Participant, _ *Approval) { p.Grant.Workspaces[0].Paths = []string{"/work/repo"} },
		"read":            func(p *Participant, _ *Approval) { p.Grant.Capabilities = []Capability{Write, Shell} },
	}
	// Each change takes away what only a folder inside the approved one needs.
	narrowed := map[string]func(*Participant, *Approval){
		"approval exclusion": func(_ *Participant, a *Approval) {
			a.ExcludedPaths = []Exclusion{{WorkspaceID: "other", Path: "/other/x"}}
		},
		"grant exclusion": func(p *Participant, _ *Approval) {
			p.Grant.ExcludedPaths = []Exclusion{{WorkspaceID: "other", Path: "/other/x"}}
		},
		"ownership":      func(p *Participant, _ *Approval) { p.MutationOwnership = NoOwnership },
		"grant shell":    func(p *Participant, _ *Approval) { p.Grant.Capabilities = []Capability{Read, Write} },
		"approval shell": func(_ *Participant, a *Approval) { a.Capabilities = []Capability{Read, Write} },
		"grant network":  func(p *Participant, _ *Approval) { p.Grant.Network = NoNetwork },
		"approval network": func(_ *Participant, a *Approval) {
			a.Network = NoNetwork
		},
	}
	run := func(approval, grant Commands, repository bool, change func(*Participant, *Approval), root string) AgentAccess {
		a, _, p := fixtures(t)
		a.Commands, p.Grant.Commands = approval, grant
		a.Network, p.Grant.Network = ApprovedNetwork, ApprovedNetwork
		if repository {
			a.Workspaces[0].GitHistoryApproved = true
			a.Workspaces[0].GitMetadata = &GitMetadata{CommonDirectory: "/work/.git"}
		}
		if change != nil {
			change(&p, &a)
		}
		return AgentWork(p, a, "work", root, now)
	}
	for _, approval := range modes {
		for _, grant := range modes {
			full := approval == FullCommands && grant == FullCommands
			for _, r := range roots {
				for _, repository := range []bool{false, true} {
					got := run(approval, grant, repository, nil, r.root)
					old := repository && r.equal
					read := old || full && (r.equal || r.below)
					if (got.Access == WriteAccess) != read || got.Allowed() != (full && read) {
						t.Fatal(approval, grant, repository, r.root, got)
					}
					for name, change := range lost {
						if got := run(approval, grant, repository, change, r.root); got.Access != "" || got.Allowed() {
							t.Fatal(name, approval, grant, repository, r.root, got)
						}
					}
					for name, change := range narrowed {
						got := run(approval, grant, repository, change, r.root)
						if got.Allowed() || (got.Access != "") != old {
							t.Fatal(name, approval, grant, repository, r.root, got)
						}
					}
				}
			}
		}
	}
}
