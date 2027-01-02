package confinement

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	processclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/process"
	"github.com/legrch/farol/pkg/fence"
)

func TestFencedPlanCarriesExactlyTheApproval(t *testing.T) {
	config, command, s, invocation, identity := fenceFixture(t)
	addScope(&s, "tools", "/approved/tools", authority.ReadAccess)
	s.Snapshot.Approval.Workspaces[0].GitHistoryApproved, s.UserGitSettings = true, true
	for _, write := range []bool{false, true} {
		command.Write = write
		selected, err := prepare(context.Background(), config, command, s, invocation, identity)
		if err != nil {
			t.Fatal(err)
		}
		p := selected.(*prepared)
		plan, _, err := p.policy.compile(s.Snapshot, p.command)
		if err != nil {
			t.Fatal(err)
		}
		access := fence.Read
		if write {
			access = fence.Write
		}
		if want := []fence.Tree{{
			Path:   "/approved/work/project",
			Device: 1,
			Inode:  31,
			Access: access,
		}, {
			Path:   "/approved/tools",
			Device: 1,
			Inode:  31,
			Access: fence.Read,
		}}; !slices.Equal(plan.Roots, want) {
			t.Fatal(write, plan.Roots)
		}
		if plan.Scratch != (fence.Tree{
			Path:   "/tmp/farol-shell-1",
			Device: 1,
			Inode:  9,
			Access: fence.Private,
		}) || !slices.Equal(plan.System, []string{"/usr"}) ||
			plan.Cwd != command.Cwd || !slices.Equal(plan.Arguments, invocation.Arguments) || plan.Executable != config.System.Tools[0] {
			t.Fatalf("%+v", plan)
		}
		if want := []fence.File{{
			Path:  "/dev/null",
			Write: true,
		}, {Path: "/owner/home/.gitconfig"}, {Path: "/owner/home/.config/git/config"},
			{Path: "/owner/home/.config/git/ignore"}, {Path: "/owner/home/.config/git/attributes"}}; !slices.Equal(plan.Files, want) {
			t.Fatal(plan.Files)
		}
		if want := []fence.Shield{{Path: "/owner/home/.farol/computer"}, {
			Path:      "/opt/farol/farol",
			WriteOnly: true,
		}}; !slices.Equal(plan.Shields, want) {
			t.Fatal(plan.Shields)
		}
		locks := map[bool]string{
			false: "0",
			true:  "1",
		}[write]
		if want := []string{"HOME=/owner/home", "TMPDIR=/tmp/farol-shell-1", "XDG_CONFIG_HOME=/owner/home/.config", "PATH=/usr/local/bin:/usr/bin", "GIT_TERMINAL_PROMPT=0",
			"GIT_OPTIONAL_LOCKS=" + locks, "LANG=C", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_ATTR_NOSYSTEM=1", "PYTHONDONTWRITEBYTECODE=1", "PYTHONNOUSERSITE=1"}; !slices.Equal(plan.Environment, want) {
			t.Fatal(plan.Environment)
		}
		if seal := selected.Seal(); seal.Root != command.Root || seal.Cwd != command.Cwd || seal.RootIdentity != command.RootIdentity || seal.Write != write || len(seal.Digest) != 64 {
			t.Fatal(seal)
		}
		if !reflect.DeepEqual(p.invocation, invocation) {
			t.Fatal(p.invocation)
		}
		if !p.MatchesPolicy(s.Snapshot) {
			t.Fatal("the same policy does not match")
		}
	}
}

func TestFencedRefusesWhatItCannotEnforce(t *testing.T) {
	for name, test := range map[string]struct {
		change func(*Config, *processclient.Command, *processclient.SeatbeltSelection, *process.Invocation)
		reason string
	}{
		"approved exclusion": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.Snapshot.Approval.ExcludedPaths = []authority.Exclusion{{
				WorkspaceID: "work",
				Path:        "/approved/work/project/not-there-yet",
			}}
		}, fence.Confined},
		"task exclusion": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.Snapshot.Participant.Grant.ExcludedPaths = []authority.Exclusion{{
				WorkspaceID: "other",
				Path:        "/APPROVED/work/project/private",
			}}
		}, fence.Confined},
		"state in a root": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.ProtectedState.Path = "/approved/work/project/state"
		}, fence.Confined},
		"no state": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.ProtectedState = nil
		}, fence.Confined},
		"approved network": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.Network = authority.ApprovedNetwork
		}, fence.Confined},
		"legacy policy": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.FilePolicy = authority.LegacyProtectedFiles
		}, fence.Confined},
		"git settings": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.UserGitSettings = true
		}, fence.Confined},
		"other tool": {func(_ *Config, c *processclient.Command, _ *processclient.SeatbeltSelection, _ *process.Invocation) {
			c.Executable = "/usr/bin/other"
		}, fence.Confined},
		"other engine": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.MechanismSHA256 = strings.Repeat("f", 64)
		}, fence.Confined},
		"stale generation": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.Snapshot.Approval.Generation++
		}, fence.Confined},
		"no commands": {func(_ *Config, _ *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			s.Snapshot.Approval.Commands = authority.NoCommands
		}, fence.Confined},
		"cwd outside": {func(_ *Config, c *processclient.Command, _ *processclient.SeatbeltSelection, _ *process.Invocation) {
			c.Cwd = "/approved/work/other"
		}, fence.Confined},
		"no task ownership": {func(_ *Config, c *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			c.Write, s.Snapshot.Participant.MutationOwnership = true, authority.NoOwnership
		}, fence.Confined},
		"other admission": {func(_ *Config, _ *processclient.Command, _ *processclient.SeatbeltSelection, i *process.Invocation) {
			i.AdmissionID = "other"
		}, fence.Confined},
		"other runtime": {func(_ *Config, _ *processclient.Command, _ *processclient.SeatbeltSelection, i *process.Invocation) {
			i.RuntimeID = "other"
		}, fence.Admission},
		"given environment": {func(_ *Config, c *processclient.Command, _ *processclient.SeatbeltSelection, _ *process.Invocation) {
			c.Environment = []string{"A=1"}
		}, fence.Admission},
		"replaced root": {func(_ *Config, c *processclient.Command, s *processclient.SeatbeltSelection, _ *process.Invocation) {
			c.Root, c.Cwd = "/approved/work/project", "/approved/work/project"
			s.Snapshot.Approval.Workspaces[0].Root = c.Root
		}, fence.Workspace},
	} {
		config, command, s, invocation, identity := fenceFixture(t)
		test.change(&config, &command, &s, &invocation)
		if selected, err := prepare(context.Background(), config, command, s, invocation, identity); selected != nil || reasonOf(err) != test.reason {
			t.Errorf("%s: %v %q", name, err, reasonOf(err))
		}
	}
	config, command, s, invocation, _ := fenceFixture(t)
	if selected, err := prepare(context.Background(), config, command, s, invocation, func(string) (authority.RootIdentity, error) {
		return authority.RootIdentity{}, errors.New("gone")
	}); selected != nil || reasonOf(err) != fence.Workspace {
		t.Fatal(err)
	}
}

func TestFencedFollowsTheCurrentPolicy(t *testing.T) {
	config, command, s, invocation, identity := fenceFixture(t)
	selected, err := prepare(context.Background(), config, command, s, invocation, identity)
	if err != nil {
		t.Fatal(err)
	}
	current := func(change func(*authority.Participant, *authority.Approval)) authority.Snapshot {
		p, a := *s.Snapshot.Participant, s.Snapshot.Approval.Clone()
		p.Grant = p.Grant.Clone()
		change(&p, &a)
		return authority.Snapshot{
			Participant: &p,
			Approval:    &a,
		}
	}
	bound := selected.(clientport.PolicyBound)
	if !bound.MatchesPolicy(current(func(*authority.Participant, *authority.Approval) {})) {
		t.Fatal("an equal policy does not match")
	}
	for name, change := range map[string]func(*authority.Participant, *authority.Approval){
		"generation":  func(p *authority.Participant, a *authority.Approval) { p.Grant.ComputerGeneration++; a.Generation++ },
		"participant": func(p *authority.Participant, _ *authority.Approval) { p.ParticipantID = "other" },
		"exclusion": func(_ *authority.Participant, a *authority.Approval) {
			a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/approved/work/project/x"}}
		},
		"removed": func(_ *authority.Participant, a *authority.Approval) { a.Workspaces = nil },
		"wider": func(p *authority.Participant, a *authority.Approval) {
			p.Grant.Workspaces = append(p.Grant.Workspaces, authority.Scope{
				WorkspaceID: "more",
				Root:        "/more",
				Mode:        authority.Subtree,
				Access:      authority.ReadAccess,
			})
			a.Workspaces = append(a.Workspaces, authority.ApprovedWorkspace{
				WorkspaceID:   "more",
				Root:          "/more",
				Access:        authority.ReadAccess,
				ShellVerified: true,
				RootIdentity: authority.RootIdentity{
					Device: "1",
					Inode:  "5",
				},
			})
		},
	} {
		if bound.MatchesPolicy(current(change)) {
			t.Error(name, "still matches")
		}
	}
	if bound.MatchesPolicy(authority.Snapshot{}) {
		t.Error("no policy matches")
	}
}

func TestEnvironmentWithoutApprovedGitSettingsReadsNoHome(t *testing.T) {
	config, _, s, _, _ := fenceFixture(t)
	got := (&policy{
		config:    config,
		selection: s,
	}).environment(false)
	if !slices.Contains(got, "XDG_CONFIG_HOME="+s.Scratch) || !slices.Contains(got, "GIT_CONFIG_GLOBAL=/dev/null") {
		t.Fatal(got)
	}
}

func TestScopesRefuseWhatTheSeatbeltRouteRefuses(t *testing.T) {
	stale := func(err error) bool {
		var failure *domain.AuthorityFailure
		return errors.As(err, &failure) && failure.Code == "PROCESS_PREPARATION_WORKSPACE_STALE"
	}
	for name, test := range map[string]struct {
		change func(*authority.Participant, *authority.Approval)
		ok     func(error) bool
	}{
		"stale": {func(_ *authority.Participant, a *authority.Approval) { a.Workspaces[1].ShellVerified = false }, stale},
		"conflict": {func(p *authority.Participant, a *authority.Approval) {
			p.Grant.Workspaces[1].Root, a.Workspaces[1].Root = "/APPROVED/work/project/tools", "/APPROVED/work/project/tools"
		}, nil},
		"twice":      {func(p *authority.Participant, _ *authority.Approval) { p.Grant.Workspaces[1].WorkspaceID = "work" }, nil},
		"unapproved": {func(p *authority.Participant, _ *authority.Approval) { p.Grant.Workspaces[1].WorkspaceID = "other" }, nil},
		"outside":    {func(p *authority.Participant, _ *authority.Approval) { p.Grant.Workspaces[1].Root = "/approved" }, nil},
		"paths":      {func(p *authority.Participant, _ *authority.Approval) { p.Grant.Workspaces[1].Paths = []string{"x"} }, nil},
		"scratch": {func(p *authority.Participant, a *authority.Approval) {
			p.Grant.Workspaces[1].Root, a.Workspaces[1].Root = "/tmp", "/tmp"
		}, nil},
		"whole disk": {func(p *authority.Participant, a *authority.Approval) {
			p.Grant.Workspaces[1].Root, a.Workspaces[1].Root = "/", "/"
		}, nil},
		"no identity": {func(_ *authority.Participant, a *authority.Approval) { a.Workspaces[1].RootIdentity.Inode = "" }, nil},
		"no access":   {func(p *authority.Participant, _ *authority.Approval) { p.Grant.Workspaces[1].Access = "" }, nil},
		"none":        {func(p *authority.Participant, _ *authority.Approval) { p.Grant.Workspaces = nil }, nil},
	} {
		_, _, s, _, _ := fenceFixture(t)
		addScope(&s, "tools", "/approved/tools", authority.ReadAccess)
		if scopes, err := scopesOf(s, true); err != nil || len(scopes) != 2 || scopes[0].access != authority.WriteAccess || scopes[1].access != authority.ReadAccess {
			t.Fatal("control", scopes, err)
		}
		test.change(s.Snapshot.Participant, s.Snapshot.Approval)
		scopes, err := scopesOf(s, true)
		if scopes != nil || test.ok == nil && reasonOf(err) != fence.Confined || test.ok != nil && !test.ok(err) {
			t.Error(name, scopes, err)
		}
	}
}

func TestCommandBounds(t *testing.T) {
	config, command, s, invocation, identity := fenceFixture(t)
	_ = config
	for name, change := range map[string]func(*process.Invocation){
		"arguments": func(i *process.Invocation) { i.Arguments = make([]string, 257) },
		"bytes":     func(i *process.Invocation) { i.Arguments = []string{strings.Repeat("a", 64*1024)} },
		"zero":      func(i *process.Invocation) { i.Arguments = []string{"a\x00b"} },
		"encoding":  func(i *process.Invocation) { i.Arguments = []string{"\xff"} },
		"input":     func(i *process.Invocation) { i.Input = make([]byte, 1024*1024+1) },
		"session":   func(i *process.Invocation) { i.SessionID = "a b" },
	} {
		value := invocation.Clone()
		change(&value)
		if selected, err := prepare(context.Background(), config, command, s, value, identity); selected != nil || reasonOf(err) != fence.Admission {
			t.Error(name, err)
		}
	}
	for _, path := range []string{"", "/", "relative", "/a/../b", "/a\nb", "/a\\b", "/a/"} {
		if plain(path) {
			t.Error("accepted", path)
		}
	}
}
