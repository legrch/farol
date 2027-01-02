package agent_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (w *world) list(t *testing.T) (capabilityport.Projects, error) {
	t.Helper()
	return w.capability(t).Projects(context.Background())
}

func paths(result capabilityport.Projects) (out []string) {
	for _, candidate := range result.Candidates {
		out = append(out, candidate.Binding.ProjectID+" "+candidate.Binding.Project.Path)
	}
	return out
}

func TestProjectsBindTheRepositoryToTheManagedProgramAndTheApproval(t *testing.T) {
	w := newWorld()
	got, err := w.list(t)
	if err != nil || len(got.Candidates) != 1 {
		t.Fatal(got, err)
	}
	root := task.Root{
		Path:               "/work/repo",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/work/repo/.git",
	}
	candidate := got.Candidates[0]
	want := task.Binding{
		Provider:     task.Codex,
		ProfileID:    "profile",
		HostID:       "host",
		ProjectID:    "one",
		WorkspaceID:  "work",
		Project:      root,
		Writer:       root,
		ModelAlias:   "default",
		Model:        "model",
		Effort:       "high",
		ConfigDigest: "digest",
	}
	if candidate.Binding != want || !candidate.Binding.Valid() || candidate.Program.Path != served.Path || candidate.Program.SHA256 != served.SHA256 ||
		candidate.Socket != w.server.Socket || candidate.Server != w.server.ServerIdentity || candidate.HostGeneration != 5 || candidate.ComputerGeneration != 3 || !candidate.ExpiresAt.Equal(time.Unix(99, 0)) {
		t.Fatal(candidate)
	}
	host := clientport.CodexHost{
		Executable: served.Path,
		SHA256:     served.SHA256,
		Socket:     w.server.Socket,
		Home:       home,
		Server:     w.server.ServerIdentity,
	}
	if len(w.attached) != 1 || w.attached[0] != host || w.count("model policy") != 1 || w.count("same") != 1 || w.count("close") != 1 {
		t.Fatal(w.attached, w.calls)
	}
}

func TestProjectsLeaveOutWhatIsNotFitAndKeepTheRest(t *testing.T) {
	w := newWorld()
	w.facts.Grant.Workspaces = []publication.GrantWorkspace{
		{WorkspaceID: "work", Root: "/work", Access: "write"},
		{WorkspaceID: "vault", Root: "/work/vault", Access: "read"},
		{WorkspaceID: "a", Root: "/twice", Access: "write"},
		{WorkspaceID: "b", Root: "/twice", Access: "write"},
	}
	w.unfit["/work/unborn"], w.unfit["/work/linked"] = true, true
	w.projects = []codex.Project{
		{ID: "z", Roots: []string{"/work/b"}},
		{
			ID:    "a",
			Roots: []string{"/work/b/nested", "/work", "/workshop", "/work/vault/repo", "/twice/repo", "/work/unborn", "/work/linked"},
		},
		{ID: "dup", Roots: []string{"/work/self", "/work/self", "/work/shared"}},
		{ID: "other", Roots: []string{"/work/shared"}},
		{ID: "not.addressable", Roots: []string{"/work/dotted"}},
	}
	got, err := w.list(t)
	if err != nil {
		t.Fatal(got, err)
	}
	if want := []string{"a /work", "z /work/b", "a /work/b/nested"}; !slices.Equal(paths(got), want) {
		t.Fatal(paths(got))
	}
	w.projects = []codex.Project{{ID: "one", Roots: []string{"/elsewhere"}}}
	if got, err := w.list(t); err != nil || len(got.Candidates) != 0 {
		t.Fatal(got, err)
	}
}

// Who may see a row is asked later, so none is left out for their number.
func TestProjectsAreListedInOrderHoweverMany(t *testing.T) {
	w := newWorld()
	w.projects = nil
	for i := 100; i >= 0; i-- {
		w.projects = append(w.projects, codex.Project{
			ID:    fmt.Sprintf("p%03d", i),
			Roots: []string{fmt.Sprintf("/work/%03d", i)},
		})
	}
	w.projects = append(w.projects, codex.Project{
		ID:    "out",
		Roots: []string{"/out"},
	})
	got, err := w.list(t)
	if err != nil || len(got.Candidates) != 101 || got.Candidates[0].Binding.ProjectID != "p000" || got.Candidates[100].Binding.ProjectID != "p100" {
		t.Fatal(got, err)
	}
}

// A proxy that did not end leaves no task unknown: none was sent.
func TestAProxyThatDoesNotEndLeavesNoTaskUnknown(t *testing.T) {
	w := newWorld()
	w.closeErr = domain.ErrUnknown
	if got, err := w.list(t); got.Candidates != nil || !errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrUnknown) {
		t.Fatal(got, err)
	}
}

func TestProjectsAnswerNothingWhenTheGroundMoved(t *testing.T) {
	refused := &domain.CodexFailure{Code: codex.SocketInvalid}
	for name, c := range map[string]struct {
		change func(*world)
		want   error
	}{
		"approval":        {func(w *world) { w.atSame(func(f *publication.AgentFacts) { f.Grant.Generation++ }) }, domain.ErrUnavailable},
		"host generation": {func(w *world) { w.atSame(func(f *publication.AgentFacts) { f.HostGeneration++ }) }, domain.ErrUnavailable},
		"host":            {func(w *world) { w.atSame(func(f *publication.AgentFacts) { f.Host.Path = "/other" }) }, domain.ErrUnavailable},
		"policy":          {func(w *world) { w.atSame(func(f *publication.AgentFacts) { f.Policy = []byte("other") }) }, domain.ErrUnavailable},
		"refusal":         {func(w *world) { w.atSame(func(f *publication.AgentFacts) { f.Grant.FullShell = false }) }, domain.ErrUnavailable},
		"same":            {func(w *world) { w.same = func() error { return refused } }, refused},
		"model":           {func(w *world) { w.modelErr = domain.ErrAgentModel }, domain.ErrAgentModel},
		"list":            {func(w *world) { w.listErr = refused }, refused},
		"close":           {func(w *world) { w.closeErr = refused }, refused},
		"first failure":   {func(w *world) { w.listErr, w.closeErr = domain.ErrAgentProject, refused }, domain.ErrAgentProject},
	} {
		w := newWorld()
		c.change(w)
		got, err := w.list(t)
		if got.Candidates != nil || !errors.Is(err, c.want) || !errors.Is(err, domain.ErrUnavailable) || w.count("close") != 1 {
			t.Error(name, got, err, w.calls)
		}
	}
}

func (w *world) atSame(change func(*publication.AgentFacts)) {
	w.same = func() error {
		w.change(change)
		return nil
	}
}

func TestProjectsEndWithTheirCaller(t *testing.T) {
	w := newWorld()
	ctx, leave := context.WithCancel(context.Background())
	w.unfit["/work/repo"] = true
	w.proven = func(string) { leave() }
	got, err := w.capability(t).Projects(ctx)
	if got.Candidates != nil || !errors.Is(err, context.Canceled) {
		t.Fatal(got, err)
	}
}

// Facts that refuse agent work are the answer of a list, and no host is touched
// for it.
func TestProjectsStartNothingWithoutFullAccess(t *testing.T) {
	w := newWorld()
	w.facts.Grant.FullShell = false
	got, err := w.list(t)
	if !errors.Is(err, domain.ErrFullAccess) || got.Candidates != nil || len(w.calls) != 0 {
		t.Fatal(got, err, w.calls)
	}
}
