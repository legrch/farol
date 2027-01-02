package publication

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strconv"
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

func TestGrantIsOfThePublicationAsItIsNow(t *testing.T) {
	ctx := context.Background()
	source, carried := granting("on-request")
	g, _, verifier := grants(source)
	grant, err := g.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	selected := selectionclient.SelectedProfile(grant.Selection).Selection
	binding := grant.Selection.Binding()
	if grant.Origin != (codex.ProfileOrigin{
		ProfileID:         "profile",
		BackendGeneration: "backend",
		OwnerID:           "owner",
	}) ||
		binding.HostID != "host" || selected.ScratchRoot != "/private/scratch" || selected.ScratchDevice != 3 || selected.ScratchInode != 4 ||
		grant.Sandbox != "workspace-write" || grant.ApprovalPolicy != "on-request" || !grant.ExpiresAt.Equal(time.Unix(2000, 0)) ||
		grant.ComputerGeneration != 6 || !grant.See || grant.Control || grant.Capabilities != (task.Capabilities{Message: true}) {
		t.Fatal(grant, selected)
	}
	if err := grant.Authority.Recheck(ctx, binding); err != nil {
		t.Fatal("recheck", err)
	}
	verifier.err = domain.ErrUnavailable
	if err := grant.Authority.Recheck(ctx, binding); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal("an executable that is not the approved one passed", err)
	}
	verifier.err = nil
	carried.Codex.Selection.Binding.Model = "other"
	if err := grant.Authority.Recheck(ctx, binding); err == nil {
		t.Fatal("a changed publication kept the grant")
	}
	carried.Codex.Selection.Binding.Model = "model"
	source.current = publicationpeer.Current{Revision: 4}
	if err := grant.Authority.Recheck(ctx, binding); err == nil {
		t.Fatal("a withdrawn publication kept the grant")
	}
	if _, err := g.Current(ctx); err != domain.ErrUnavailable {
		t.Fatal("a withdrawn publication granted", err)
	}
}

// A client is kept for a selection. The same publication made again is granted
// the same one, which keeps it; a changed one is granted another, which does not
// take it over, and the earlier grant no longer passes.
func TestAnIdenticalRepublicationGrantsTheSameSelection(t *testing.T) {
	ctx := context.Background()
	source, carried := granting("on-request")
	g, _, _ := grants(source)
	first, err := g.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	same := *carried.Codex
	source.current = publicationpeer.Current{
		Published: true,
		Fence:     "4",
		Revision:  4,
		Carried:   &Selection{Codex: &same},
	}
	again, err := g.Current(ctx)
	if err != nil || again.Selection != first.Selection {
		t.Fatal("a republication changed the selection", err)
	}
	if err := first.Authority.Recheck(ctx, first.Selection.Binding()); err != nil {
		t.Fatal("a republication ended the grant", err)
	}
	changed := same
	changed.Selection.SocketPath = "/fixture/other-socket"
	source.current = publicationpeer.Current{
		Published: true,
		Fence:     "5",
		Revision:  5,
		Carried:   &Selection{Codex: &changed},
	}
	other, err := g.Current(ctx)
	if err != nil || other.Selection == first.Selection {
		t.Fatal("a changed publication kept the selection", err)
	}
	if err := first.Authority.Recheck(ctx, first.Selection.Binding()); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("the earlier grant outlived its publication", err)
	}
}

func TestNoGrantWithoutTheRightTheRouteAndAPolicyThatAsks(t *testing.T) {
	ctx := context.Background()
	refused := func(name string, g Grants) {
		t.Helper()
		if grant, err := g.Current(ctx); err != domain.ErrUnavailable || grant != nil {
			t.Fatal(name, grant, err)
		}
	}
	source, _ := granting("untrusted")
	g, opened, _ := grants(source)
	if _, err := g.Current(ctx); err != nil {
		t.Fatal(err)
	}
	g.See, g.Control = false, true
	opened.opens, source.visits = 0, 0
	refused("control without sight", g)
	if opened.opens != 0 || source.visits != 0 {
		t.Fatal("something was read without the right to see", opened.opens, source.visits)
	}
	for _, policy := range []string{"never", "on-failure"} {
		source, _ = granting(policy)
		g, _, _ = grants(source)
		refused(policy, g)
	}
	source, _ = granting("on-request")
	g, opened, _ = grants(source)
	opened.err = domain.ErrUnavailable
	refused("no scratch", g)
	if source.visits != 0 {
		t.Fatal("a route without a scratch was read", source.visits)
	}
	source, carried := granting("on-request")
	g, _, _ = grants(source)
	carried.Codex.Approved = false
	refused("not approved", g)
	for name, change := range map[string]func(*Grants){
		"no scratch directory": func(g *Grants) { g.Scratch = nil },
		"no verifier":          func(g *Grants) { g.Verifier = nil },
		"no clock":             func(g *Grants) { g.Now = nil },
		"another host":         func(g *Grants) { g.HostID = "other" },
	} {
		source, _ = granting("on-request")
		g, _, _ = grants(source)
		change(&g)
		refused(name, g)
	}
}

func TestJournalSelectionCannotReachTheProvider(t *testing.T) {
	source, carried := granting("on-request")
	g, _, _ := grants(source)
	g.Control, g.Create = true, true
	s := carried.Codex
	carried.Journal, carried.Codex = s, nil
	s.State = selectionclient.AuthorityJournal
	s.Approved, s.Selection.FullShell = false, false
	s.ComputerGeneration++
	s.VerifiedComputerGeneration, s.VerifiedWorkspaceID = 0, ""
	ctx := context.Background()
	grant, err := g.Current(ctx)
	if err != nil || grant.Control || grant.Capabilities != (task.Capabilities{}) || grant.RecheckJournal(ctx, grant.Selection.Binding()) != nil {
		t.Fatal(grant, err)
	}
	if grant.Authority.Recheck(ctx, grant.Selection.Binding()) == nil {
		t.Fatal("provider authority survived withdrawal")
	}
}

// listening is a stand-in Codex socket in a short disposable folder. replace
// takes its name for another socket, or for none; the earlier ones keep their
// inodes.
func listening(t *testing.T, name string) (path string, replace func(again bool)) {
	t.Helper()
	folder, err := os.MkdirTemp("/tmp", "g")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(folder) })
	if folder, err = filepath.EvalSymlinks(folder); err != nil {
		t.Fatal(err)
	}
	path = folder + name
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	old := 0
	listen := func() {
		listener, err := net.ListenUnix("unix", &net.UnixAddr{
			Name: path,
			Net:  "unix",
		})
		if err != nil {
			t.Fatal(err)
		}
		listener.SetUnlinkOnClose(false)
		t.Cleanup(func() { _ = listener.Close() })
		if err := os.Chmod(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	listen()
	return path, func(again bool) {
		t.Helper()
		if _, err := os.Lstat(path); err == nil {
			old++
			if err := os.Rename(path, path+strconv.Itoa(old)); err != nil {
				t.Fatal(err)
			}
		}
		if again {
			listen()
		}
	}
}

func TestEveryReadOfAGrantMeasuresTheServer(t *testing.T) {
	ctx := context.Background()
	socket, replace := listening(t, "/s")
	source, carried := granting("on-request")
	carried.Codex.Selection.SocketPath = socket
	g, _, _ := grants(source)
	made := 0
	verifier := &verified{}
	g.Verifier = func() selectionclient.SelectionVerifier { made++; return verifier }
	current := func(name string) (*capabilityport.HandoffGrant, task.Binding) {
		t.Helper()
		grant, err := g.Current(ctx)
		if err != nil {
			t.Fatal(name, err)
		}
		if got := selectionclient.SelectedProfile(grant.Selection).Selection.Server; got != boundaryclient.ServerOf(socket) {
			t.Fatal(name, "not the server that listens", got)
		}
		return grant, grant.Selection.Binding()
	}
	first, binding := current("first")
	if err := first.Authority.Recheck(ctx, binding); err != nil {
		t.Fatal(err)
	}
	stored := func(name string) {
		t.Helper()
		if err := first.RecheckJournal(ctx, binding); err != nil {
			t.Fatal(name, "stored work was withheld", err)
		}
		if err := first.Authority.Recheck(ctx, binding); !errors.Is(err, domain.ErrIdentity) {
			t.Fatal(name, "the grant of the former server still writes", err)
		}
	}
	replace(false)
	stored("stopped")
	none, _ := current("no server")
	if err := none.RecheckJournal(ctx, binding); err != nil {
		t.Fatal("no server", err)
	}
	replace(true)
	stored("replaced")
	if err := none.Authority.Recheck(ctx, binding); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("a grant made without a server took one", err)
	}
	next, _ := current("after")
	if err := next.Authority.Recheck(ctx, binding); err != nil || next.Selection == first.Selection {
		t.Fatal("no grant of the server that listens", err)
	}
	if made != 3 {
		t.Fatal("one verifier for each authority", made)
	}
}

func TestJournalRecheckKeepsTheOriginalOwnerAndBinding(t *testing.T) {
	ctx := context.Background()
	source, carried := granting("on-request")
	g, _, verifier := grants(source)
	grant, err := g.Current(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b := grant.Selection.Binding()
	if err := grant.RecheckJournal(ctx, b); err != nil {
		t.Fatal(err)
	}
	verifier.err = domain.ErrIdentity
	if err := grant.RecheckJournal(ctx, b); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("ignored physical mismatch", err)
	}
	verifier.err = nil
	source.identity.OwnerID = "another"
	if err := grant.RecheckJournal(ctx, b); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("changed owner", err)
	}
	source.identity.OwnerID = "owner"
	carried.Codex.Selection.Binding.Model = "another"
	if err := grant.RecheckJournal(ctx, b); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("changed publication", err)
	}
}
