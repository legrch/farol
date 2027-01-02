package shell

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestAccountRecordAndTransport(t *testing.T) {
	for system, raw := range map[string]string{
		"darwin": "name: owner\nuid: 42\ndir: /home/owner\nshell: /bin/zsh\n\n",
		"linux":  "owner:x:42:42::/home/owner:/bin/zsh\n",
	} {
		a, err := parseAccount(system, "42", raw)
		if err != nil || a != (account{"owner", "/home/owner", "/bin/zsh"}) {
			t.Fatal(system)
		}
		if _, err = parseAccount(system, "43", raw); err == nil {
			t.Fatal("wrong account")
		}
		env := a.environment([]string{"HOME=/other", "PATH=/my/bin", "SHELL=/other", "FAROL_TRANSPORT=private", "ELECTRON_RUN_AS_NODE=1", "NODE_CHANNEL_FD=4"})
		if !slices.Equal(env, []string{"HOME=/home/owner", "SHELL=/bin/zsh", "USER=owner", "LOGNAME=owner", "PATH=/my/bin"}) {
			t.Fatal("login environment mismatch")
		}
	}
}

func TestFullSelectsWithoutRestrictedSupport(t *testing.T) {
	now := time.Now()
	home, work, outside := t.TempDir(), t.TempDir(), t.TempDir()
	owner := account{"owner", home, "/bin/bash"}
	full := fullSelection(t.Context(), fixedClock{now}, func(context.Context) (account, error) { return owner, nil })
	if ForGrant(authority.FullCommands, nil, t.Context(), fixedClock{now}) == nil || ForGrant(authority.WorkspaceCommands, func() capabilityport.ShellSelector { return nil }, t.Context(), fixedClock{now}) != nil {
		t.Fatal("mode fallback")
	}
	p := authority.Participant{
		ParticipantID:     "main",
		MutationOwnership: authority.TaskOwnership,
	}
	p.Grant.Commands, p.Grant.Network, p.Grant.Capabilities, p.Grant.ExpiresAt = authority.FullCommands, authority.ApprovedNetwork, []authority.Capability{authority.Shell}, now.Add(time.Hour)
	a := authority.Approval{
		Commands:     p.Grant.Commands,
		Network:      p.Grant.Network,
		Capabilities: p.Grant.Capabilities,
		ExpiresAt:    p.Grant.ExpiresAt,
	}
	l := admitted{
		snapshot: authority.Snapshot{
			Approval:    &a,
			Participant: &p,
		},
		deadline: a.ExpiresAt,
	}
	input := process.ShellInput{
		Command:     "true",
		RelativeCwd: ".",
	}
	check := func(want string) {
		t.Helper()
		want, err := filepath.EvalSymlinks(want)
		if err != nil {
			t.Fatal(err)
		}
		selection, err := full.Select(t.Context(), capabilityport.SelectShellParams{
			Execution: l,
			Input:     input,
		})
		if err != nil || selection == nil || selection.Prepared == nil || selection.Workspace != nil || selection.Prepared.Seal().Cwd != want || !selection.Prepared.Seal().Write || !selection.Prepared.Seal().Full {
			t.Fatal("wrong preparation", err)
		}
	}
	check(home)
	a.Workspaces = []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: work, Access: authority.ReadAccess}}
	input.WorkspaceID = "work"
	check(work)
	input.RelativeCwd = outside
	check(outside)
	for _, path := range []string{outside + "/nested", outside + "/dest", work + "/dest"} {
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside+"/nested", work+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(work+"/regular", nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"link/../dest", work + "/link/../dest"} {
		input.RelativeCwd = path
		check(outside + "/dest")
	}
	for _, path := range []string{outside + "/missing", "missing/..", "regular/.."} {
		input.RelativeCwd = path
		if got, err := full.Select(t.Context(), capabilityport.SelectShellParams{
			Execution: l,
			Input:     input,
		}); got != nil || err == nil {
			t.Fatal("invalid directory", path)
		}
	}
	p.Grant.Commands = authority.WorkspaceCommands
	input.RelativeCwd = "."
	if got, err := full.Select(t.Context(), capabilityport.SelectShellParams{
		Execution: l,
		Input:     input,
	}); got != nil || err == nil {
		t.Fatal("restricted grant ran full")
	}
}

func TestWorkspaceLoginResolvesOnlyAbsoluteToolDirectories(t *testing.T) {
	dir := t.TempDir()
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", ".:"+dir+":"+dir+"/missing")
	t.Setenv("BASH_ENV", "never-source")
	t.Setenv("LANG", "C")
	login := (account{"owner", "/home/owner", "/bin/zsh"}).workspaceLogin(t.TempDir(), "")
	if login.Path != real || login.User != "owner" || login.Shell != "/bin/zsh" || login.Lang != "C" {
		t.Fatal("wrong workspace login")
	}
}

func TestFinderToolPath(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := account{"owner", root + "/home", "/bin/bash"}
	t.Setenv("PATH", "/usr/bin:/bin:/usr/sbin:/sbin")
	var want []string
	for _, dir := range []string{"home/.local/bin", "home/go/bin", "home/.cargo/bin", "opt/homebrew/bin", "opt/homebrew/sbin", "usr/local/bin", "clt/bin", "usr/bin", "bin", "usr/sbin", "sbin", "usr/local/go/bin", "home/.volta/bin", "home/.bun/bin", "home/.nvm/versions/node/v24.10.0/bin", "home/.asdf/shims"} {
		want = append(want, filepath.Join(root, dir))
	}
	for _, dir := range append(slices.Clone(want), a.home+"/.nvm/versions/node/v24.9.9/bin", a.home+"/.nvm/versions/node/v99.0.0-beta/bin") {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if got := filepath.SplitList(a.workspaceLogin(root, root+"/clt/bin").Path); !slices.Equal(got, want) {
		t.Fatalf("Finder PATH %q", got)
	}
	t.Setenv("PATH", "/bin:"+want[3]+":"+want[3]+":/usr/bin/")
	first := want[3]
	want = append([]string{first}, slices.Delete(want, 3, 4)...)
	if got := filepath.SplitList(a.workspaceLogin(root, root+"/clt/bin").Path); !slices.Equal(got, want) {
		t.Fatalf("developer PATH %q", got)
	}
}
