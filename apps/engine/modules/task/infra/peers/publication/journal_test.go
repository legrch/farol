package publication

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	gitclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/git"
)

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
	root, err := gitclient.Client{}.Repository(context.Background(), repository)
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
	for name, journalOnly := range map[string]bool{
		"Workspace only": false,
		"journal only":   true,
	} {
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
		if _, err := codexclient.NewNative().Clients.Open(clientport.OpenParams{
			Selection: grant.Selection,
			Grant:     func(context.Context, task.Binding) error { return nil },
			Dispatch:  func(context.Context, task.Intent) error { return nil },
		}); err == nil {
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
		"withdrawn":           func(c *agentCase, _ task.Binding) { c.src.current = publicationpeer.Current{Revision: 4} },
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
