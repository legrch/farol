package publication

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/approval"
	publicationapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/source"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
)

type scratchAt struct{ inode uint64 }

func (s *scratchAt) Open(context.Context) (repo.Scratch, error) {
	if s.inode == 0 {
		return repo.Scratch{}, domain.ErrUnavailable
	}
	return repo.Scratch{Path: "/private/scratch", Device: 3, Inode: s.inode}, nil
}

// agentCase is a publication an owner approved for agents, with one project of
// it and the socket its Codex listens on.
type agentCase struct {
	t         *testing.T
	src       *scripted
	settings  []byte
	approval  approval.Response
	grants    *AgentGrants
	candidate publication.Candidate
	scratch   *scratchAt
	verifier  *verified
	made      int
	now       time.Time
	server    func(again bool)
}

func agentGrants(t *testing.T) *agentCase {
	t.Helper()
	socket, replace := listening(t, "/app-server-control/app-server-control.sock")
	home := filepath.Dir(filepath.Dir(socket))
	root := task.Root{Path: "/work/repo", Device: "1", Inode: "2", GitCommonDirectory: "/work/repo/.git"}
	witness := codex.Witness{BaseSchemaSHA256: strings.Repeat("c", 64), SchemaSHA256: strings.Repeat("e", 64)}
	c := &agentCase{t: t, server: replace, scratch: &scratchAt{inode: 4}, verifier: &verified{}, now: time.Unix(1000, 0),
		settings: agentSettings(`{"a":1}`, agentHost), approval: agentApproval()}
	c.approval.Excluded = nil
	c.approval.Workspaces[0].Root = "/work"
	c.src, _ = selected()
	c.publish()
	reader := agents(c.src)
	reader.Now = func() time.Time { return c.now }
	c.grants = &AgentGrants{Agents: reader, HostID: "host", Home: home, Scratch: c.scratch.Open,
		Verifier: func() codexclient.SelectionVerifier { c.made++; return c.verifier }, Now: func() time.Time { return c.now }}
	c.candidate = publication.Candidate{
		Binding: task.Binding{Provider: task.Codex, ProfileID: "profile", HostID: "host", ProjectID: "project", WorkspaceID: "work",
			Project: root, Writer: root, ModelAlias: "default", Model: "model", Effort: "high", ConfigDigest: strings.Repeat("a", 64)},
		Program: codex.Probed{Path: "/opt/codex", SHA256: strings.Repeat("b", 64), Protocol: codex.Protocol,
			Handoff:  codex.Witness{BaseSchemaSHA256: strings.Repeat("d", 64), SchemaSHA256: strings.Repeat("c", 64)},
			Followup: witness, Message: witness, Interrupt: witness, Unattended: witness},
		Socket: socket, Server: codexclient.ServerOf(socket), HostGeneration: 4, ComputerGeneration: 9,
	}
	return c
}

// publish makes the publication of the settings and the approval as they are.
func (c *agentCase) publish() {
	c.t.Helper()
	carrier := Carrier{Join: joinFunc(func(context.Context, *publication.Facts, publication.Grant) (*publication.Publication, error) {
		return nil, nil
	})}
	carried, err := carrier.Carry(context.Background(), &source.Facts{Settings: c.settings}, c.approval)
	if err != nil {
		c.t.Fatal(err)
	}
	c.src.current = publicationapi.Current{Published: true, Fence: "3", Revision: 3, Carried: carried, ExpiresAt: c.approval.ExpiresAt}
}

func (c *agentCase) execute() (*capability.HandoffGrant, error) {
	return c.grants.Execute(context.Background(), c.candidate)
}

func (c *agentCase) granted() *capability.HandoffGrant {
	c.t.Helper()
	grant, err := c.execute()
	if err != nil {
		c.t.Fatal(err)
	}
	return grant
}

func TestAgentGrantIsOfAWritableUnattendedProject(t *testing.T) {
	ctx := context.Background()
	c := agentGrants(t)
	c.grants.Retained = new(Retained)
	grant := c.granted()
	selection := codexclient.SelectedProfile(grant.Selection)
	selected := selection.Selection
	want := c.candidate.Binding
	if grant.Origin != (codex.ProfileOrigin{ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner"}) ||
		grant.ComputerGeneration != 9 || grant.Sandbox != "workspace-write" || grant.ApprovalPolicy != "never" ||
		!grant.See || !grant.Control || grant.Capabilities != (task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true}) ||
		grant.Selection.Binding() != want || !selected.FullShell || !selection.Measured || selection.Followup == (codexclient.FollowupQualification{}) ||
		selected.ExpectedCodexHome != c.grants.Home || selected.SocketPath != c.candidate.Socket || selected.Server != codexclient.ServerOf(c.candidate.Socket) ||
		selected.ScratchInode != 4 || selected.SchemaSHA256 != strings.Repeat("c", 64) ||
		!selected.GrantedAt.Equal(c.now) || !grant.ExpiresAt.Equal(c.now.Add(stopWindow)) {
		t.Fatal(grant, selected)
	}
	if err := grant.Authority.Recheck(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := grant.RecheckJournal(ctx, want); err != nil {
		t.Fatal(err)
	}
	if _, _, held := c.grants.Retained.of(want); !held || c.made != 1 {
		t.Fatal("not retained for the stop, or a verifier per check", held, c.made)
	}
	c.verifier.err = domain.ErrIdentity
	if err := grant.Authority.Recheck(ctx, want); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("ignored the physical check", err)
	}
	// Without a follow-up proof there is no continuing, and nothing else is lost.
	c.candidate.Program.Followup = codex.Witness{}
	if got := c.granted().Capabilities; got != (task.Capabilities{Create: true, Message: true, Cancel: true}) {
		t.Fatal(got)
	}
}

// "never" is granted to an agent here and still refused to a saved route.
func TestNeverIsNotGrantedToASavedRoute(t *testing.T) {
	if grant := agentGrants(t).granted(); grant.ApprovalPolicy != "never" {
		t.Fatal(grant)
	}
	src, _ := granting("never")
	g, _, _ := grants(src)
	if grant, err := g.Current(context.Background()); err != domain.ErrUnavailable || grant != nil {
		t.Fatal(grant, err)
	}
}

func TestAgentGrantRefusesWhatTheCandidateDoesNotName(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*agentCase)
		want   error
	}{
		"no handoff":            {func(c *agentCase) { c.candidate.Program.Handoff = codex.Witness{} }, domain.ErrUnavailable},
		"no message":            {func(c *agentCase) { c.candidate.Program.Message = codex.Witness{} }, domain.ErrUnavailable},
		"no interrupt":          {func(c *agentCase) { c.candidate.Program.Interrupt = codex.Witness{} }, domain.ErrUnavailable},
		"no unattended":         {func(c *agentCase) { c.candidate.Program.Unattended = codex.Witness{} }, domain.ErrUnavailable},
		"host generation":       {func(c *agentCase) { c.candidate.HostGeneration++ }, domain.ErrIdentity},
		"computer generation":   {func(c *agentCase) { c.candidate.ComputerGeneration++ }, domain.ErrIdentity},
		"another socket":        {func(c *agentCase) { c.candidate.Socket += "x" }, domain.ErrIdentity},
		"no server identity":    {func(c *agentCase) { c.candidate.Server = codex.ServerIdentity{} }, domain.ErrIdentity},
		"server replaced":       {func(c *agentCase) { c.server(true) }, domain.ErrIdentity},
		"server stopped":        {func(c *agentCase) { c.server(false) }, domain.ErrIdentity},
		"another workspace":     {func(c *agentCase) { c.candidate.Binding.WorkspaceID = "other" }, domain.ErrIdentity},
		"project is not writer": {func(c *agentCase) { c.candidate.Binding.Project.Inode = "7" }, domain.ErrIdentity},
		"another profile":       {func(c *agentCase) { c.candidate.Binding.ProfileID = "other" }, domain.ErrIdentity},
		"another host":          {func(c *agentCase) { c.candidate.Binding.HostID = "other" }, domain.ErrIdentity},
		"outside the folders": {func(c *agentCase) {
			c.candidate.Binding.Writer.Path, c.candidate.Binding.Project.Path = "/elsewhere", "/elsewhere"
		}, domain.ErrAgentWorkspace},
		"full access off": {func(c *agentCase) { c.approval.FullShell = false; c.publish() }, domain.ErrFullAccess},
		"read only":       {func(c *agentCase) { c.approval.Workspaces[0].Access = "read"; c.publish() }, domain.ErrAgentWorkspace},
		"excluded":        {func(c *agentCase) { c.approval.Excluded = []string{"other"}; c.publish() }, domain.ErrAgentWorkspace},
		"journal only":    {func(c *agentCase) { c.approval.FullShell, c.approval.JournalOnly = false, true; c.publish() }, domain.ErrFullAccess},
		"no publication":  {func(c *agentCase) { c.src.absent = true }, domain.ErrUnavailable},
		"no scratch":      {func(c *agentCase) { c.scratch.inode = 0 }, domain.ErrUnavailable},
		"no verifier":     {func(c *agentCase) { c.grants.Verifier = nil }, domain.ErrUnavailable},
		"no clock":        {func(c *agentCase) { c.grants.Now = nil }, domain.ErrUnavailable},
	} {
		subject := agentGrants(t)
		c.change(subject)
		if grant, err := subject.execute(); err != c.want || grant != nil {
			t.Error(name, grant, err)
		}
	}
}

func TestEachChangedFactEndsALiveAgentGrant(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*agentCase){
		"host generation": func(c *agentCase) {
			c.settings = []byte(strings.Replace(string(c.settings), `"generation":"4"`, `"generation":"5"`, 1))
			c.publish()
		},
		"host": func(c *agentCase) {
			c.settings = []byte(strings.Replace(string(c.settings), "/opt/codex", "/opt/other", 1))
			c.publish()
		},
		"computer generation": func(c *agentCase) { c.approval.Generation++; c.publish() },
		"full access off":     func(c *agentCase) { c.approval.FullShell = false; c.publish() },
		"policy":              func(c *agentCase) { c.settings = agentSettings(`{"a":2}`, agentHost); c.publish() },
		"workspace gone":      func(c *agentCase) { c.approval.Workspaces = nil; c.publish() },
		"workspace read only": func(c *agentCase) { c.approval.Workspaces[0].Access = "read"; c.publish() },
		"origin":              func(c *agentCase) { c.src.identity.OwnerID = "other" },
		"withdrawn":           func(c *agentCase) { c.src.current = publicationapi.Current{Revision: 4} },
		"server replaced":     func(c *agentCase) { c.server(true) },
		"server stopped":      func(c *agentCase) { c.server(false) },
		"scratch replaced":    func(c *agentCase) { c.scratch.inode++ },
		"window over":         func(c *agentCase) { c.now = c.now.Add(stopWindow) },
	} {
		c := agentGrants(t)
		grant := c.granted()
		binding := grant.Selection.Binding()
		change(c)
		if err := grant.Authority.Recheck(ctx, binding); err == nil {
			t.Error(name, "the grant stood")
		}
	}
}

func TestAgentGrantsShareOneWindow(t *testing.T) {
	c := agentGrants(t)
	began := c.now
	first := c.granted()
	c.now = began.Add(time.Hour)
	second := c.granted()
	if first.Selection != second.Selection || !second.ExpiresAt.Equal(first.ExpiresAt) {
		t.Fatal("a later grant made another selection", first, second)
	}
	c.now = began.Add(stopWindow - stopMargin)
	third := c.granted()
	if !third.ExpiresAt.Equal(c.now.Add(stopWindow)) || third.Selection == first.Selection {
		t.Fatal("the window did not move in time", third)
	}
	if err := first.Authority.Recheck(context.Background(), first.Selection.Binding()); err != nil {
		t.Fatal("a grant lost its own window", err)
	}
}

// A renewal at the same generation keeps a grant alive past the expiry it was
// made under, and an expired approval refuses it until then.
func TestAgentGrantStandsWhileTheApprovalLives(t *testing.T) {
	ctx := context.Background()
	c := agentGrants(t)
	c.src.current.ExpiresAt = c.now.Add(time.Hour)
	grant := c.granted()
	binding := grant.Selection.Binding()
	if err := grant.Authority.Recheck(ctx, binding); err != nil {
		t.Fatal(err)
	}
	c.now = c.now.Add(time.Hour)
	if err := grant.Authority.Recheck(ctx, binding); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("the grant outlived the approval", err)
	}
	if made, err := c.execute(); err != domain.ErrUnavailable || made != nil {
		t.Fatal("a grant of an expired approval", made, err)
	}
	c.src.current.ExpiresAt = c.now.Add(time.Hour)
	if err := grant.Authority.Recheck(ctx, binding); err != nil {
		t.Fatal("a renewal ended the grant", err)
	}
}

// stored is a repository of a commit below a real folder that the publication
// approves for reading alone.
func stored(t *testing.T) (*agentCase, task.Binding) {
	t.Helper()
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repository := workspace + "/repo"
	for path, content := range map[string]string{
		"/.git/HEAD":            "ref: refs/heads/main\n",
		"/.git/config":          "[core]\n\trepositoryformatversion = 0\n",
		"/.git/refs/heads/main": strings.Repeat("1", 40) + "\n",
		"/.git/objects/keep":    "",
	} {
		if err := os.MkdirAll(filepath.Dir(repository+path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(repository+path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := codexclient.Folders{}.Repository(context.Background(), repository)
	if err != nil {
		t.Fatal(err)
	}
	c := agentGrants(t)
	c.approval.FullShell = false
	c.approval.Workspaces[0].Root, c.approval.Workspaces[0].Access = workspace, "read"
	c.publish()
	binding := c.candidate.Binding
	binding.Project, binding.Writer = root, root
	return c, binding
}

func TestJournalGrantReadsStoredWorkAndNothingElse(t *testing.T) {
	ctx := context.Background()
	for name, journalOnly := range map[string]bool{"Workspace only": false, "journal only": true} {
		c, binding := stored(t)
		c.approval.JournalOnly = journalOnly
		c.publish()
		grant, err := c.grants.Journal(ctx, binding)
		if err != nil {
			t.Fatal(name, err)
		}
		if !grant.See || grant.Control || grant.Capabilities != (task.Capabilities{}) || grant.Selection.Binding() != binding ||
			grant.ComputerGeneration != 9 || !grant.ExpiresAt.Equal(c.now.Add(stopWindow)) || grant.Origin.OwnerID != "owner" {
			t.Fatal(name, grant)
		}
		if err := grant.RecheckJournal(ctx, binding); err != nil {
			t.Fatal(name, err)
		}
		if err := grant.Authority.Recheck(ctx, binding); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(name, "stored work gave authority", err)
		}
		if _, err := grant.Authority.Resolve(ctx, task.Selection{}); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(name, "resolved", err)
		}
		other := binding
		other.Model = "other"
		if err := grant.RecheckJournal(ctx, other); err != domain.ErrIdentity {
			t.Fatal(name, "another binding", err)
		}
		// No client can be made of a selection that names no program.
		if _, err := codexclient.NewNative().Clients.Open(grant.Selection, func(context.Context, task.Binding) error { return nil },
			func(context.Context, task.Intent) error { return nil }); err == nil {
			t.Fatal(name, "a client was made")
		}
	}
}

func TestJournalGrantRefusesAnotherBinding(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		change func(*agentCase, *task.Binding)
		want   error
	}{
		"profile":        {func(_ *agentCase, b *task.Binding) { b.ProfileID = "other" }, domain.ErrIdentity},
		"host":           {func(_ *agentCase, b *task.Binding) { b.HostID = "other" }, domain.ErrIdentity},
		"workspace":      {func(_ *agentCase, b *task.Binding) { b.WorkspaceID = "other" }, domain.ErrIdentity},
		"folder":         {func(_ *agentCase, b *task.Binding) { b.Writer.Path = "/elsewhere" }, domain.ErrAgentWorkspace},
		"excluded":       {func(c *agentCase, _ *task.Binding) { c.approval.Excluded = []string{"work"}; c.publish() }, domain.ErrAgentWorkspace},
		"no publication": {func(c *agentCase, _ *task.Binding) { c.src.absent = true }, domain.ErrUnavailable},
		"no clock":       {func(c *agentCase, _ *task.Binding) { c.grants.Now = nil }, domain.ErrUnavailable},
	} {
		subject, binding := stored(t)
		c.change(subject, &binding)
		if grant, err := subject.grants.Journal(ctx, binding); err != c.want || grant != nil {
			t.Error(name, grant, err)
		}
	}
}

func TestEachChangedFactEndsAJournalGrant(t *testing.T) {
	ctx := context.Background()
	for name, change := range map[string]func(*agentCase, task.Binding){
		"computer generation": func(c *agentCase, _ task.Binding) { c.approval.Generation++; c.publish() },
		"workspace gone":      func(c *agentCase, _ task.Binding) { c.approval.Workspaces = nil; c.publish() },
		"origin":              func(c *agentCase, _ task.Binding) { c.src.identity.OwnerID = "other" },
		"withdrawn":           func(c *agentCase, _ task.Binding) { c.src.current = publicationapi.Current{Revision: 4} },
		"window over":         func(c *agentCase, _ task.Binding) { c.now = c.now.Add(stopWindow) },
		"folder replaced": func(_ *agentCase, b task.Binding) {
			if err := os.Rename(b.Writer.Path, b.Writer.Path+"-was"); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(b.Writer.Path+"/.git", 0o700); err != nil {
				t.Fatal(err)
			}
		},
	} {
		c, binding := stored(t)
		grant, err := c.grants.Journal(ctx, binding)
		if err != nil {
			t.Fatal(name, err)
		}
		change(c, binding)
		if err := grant.RecheckJournal(ctx, binding); err == nil {
			t.Error(name, "the grant stood")
		}
	}
}

// A folder is bound by its path and Git common directory. A linked worktree of a
// saved route is read too, under the repository it belongs to.
func TestJournalGrantBindsAFolderByPathAndGitDirectory(t *testing.T) {
	ctx := context.Background()
	c, binding := stored(t)
	told := func(b task.Binding) error {
		grant, err := c.grants.Journal(ctx, b)
		if err != nil {
			return err
		}
		return grant.RecheckJournal(ctx, b)
	}
	renumbered := binding
	renumbered.Project.Device, renumbered.Project.Inode, renumbered.Writer = "9", "9", renumbered.Project
	renumbered.Writer.Device, renumbered.Writer.Inode = "9", "9"
	if err := told(renumbered); err != nil {
		t.Fatal("renumbered", err)
	}
	// Another repository takes the path: a linked worktree of its own history.
	repository := binding.Writer.Path
	other := filepath.Join(filepath.Dir(repository), "other")
	if err := os.Rename(repository, other); err != nil {
		t.Fatal(err)
	}
	admin := other + "/.git/worktrees/repo"
	for path, content := range map[string]string{
		repository + "/.git": "gitdir: " + admin + "\n",
		admin + "/HEAD":      "ref: refs/heads/main\n",
		admin + "/commondir": "../..\n",
		admin + "/gitdir":    repository + "/.git\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := told(binding); err != domain.ErrIdentity {
		t.Fatal("another repository", err)
	}
	linked := binding
	linked.Project.Path, linked.Project.GitCommonDirectory = other, other+"/.git"
	linked.Writer.GitCommonDirectory = other + "/.git"
	if err := told(linked); err != nil {
		t.Fatal("a linked worktree", err)
	}
	if err := os.RemoveAll(repository); err != nil {
		t.Fatal(err)
	}
	if err := told(linked); err != domain.ErrIdentity {
		t.Fatal("a missing folder", err)
	}
}
