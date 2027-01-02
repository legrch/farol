package publication

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	publicationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/publication"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func (c *agentCase) execute() (*capabilityport.HandoffGrant, error) {
	return c.grants.Execute(context.Background(), c.candidate)
}

func (c *agentCase) granted() *capabilityport.HandoffGrant {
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
	selection := selectionclient.SelectedProfile(grant.Selection)
	selected := selection.Selection
	want := c.candidate.Binding
	if grant.Origin != (codex.ProfileOrigin{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
	}) ||
		grant.ComputerGeneration != 9 || grant.Sandbox != "workspace-write" || grant.ApprovalPolicy != "never" ||
		!grant.See || !grant.Control || grant.Capabilities != (task.Capabilities{
		Create:   true,
		Continue: true,
		Message:  true,
		Cancel:   true,
	}) ||
		grant.Selection.Binding() != want || !selected.FullShell || !selection.Measured || selection.Followup == (selectionclient.FollowupQualification{}) ||
		selected.ExpectedCodexHome != c.grants.Home || selected.SocketPath != c.candidate.Socket || selected.Server != boundaryclient.ServerOf(c.candidate.Socket) ||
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
	if got := c.granted().Capabilities; got != (task.Capabilities{
		Create:  true,
		Message: true,
		Cancel:  true,
	}) {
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
		"withdrawn":           func(c *agentCase) { c.src.current = publicationpeer.Current{Revision: 4} },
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
