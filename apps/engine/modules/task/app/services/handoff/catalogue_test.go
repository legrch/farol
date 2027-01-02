package handoff

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

// listed is a second project beside that of the saved route, both listed.
func (e *engine) listed() (first, second publication.Candidate) {
	bound := e.Grant.Selection.Binding()
	other := bound
	other.ProjectID, other.Project = "another", task.Root{
		Path:               "/fixture/other",
		Device:             "1",
		Inode:              "3",
		GitCommonDirectory: "/fixture/other/.git",
	}
	other.Writer = other.Project
	first = handofffixture.Candidate(bound, e.Grant.ComputerGeneration, e.Grant.ExpiresAt)
	second = handofffixture.Candidate(other, e.Grant.ComputerGeneration, e.Grant.ExpiresAt)
	e.Listed = []publication.Candidate{first, second}
	return first, second
}

func (e *engine) catalogued() (*CatalogueResult, error) {
	return e.call(handofffixture.Allowed).Catalogue(context.Background(), CatalogueQuery{})
}

// The saved route says nothing here: the list is that of the running Codex.
func TestCatalogueNamesTheProjectsTheCallerMayWorkIn(t *testing.T) {
	e := start(t)
	first, second := e.listed()
	e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
		return q.Root == "/fixture/other" && q.Sandbox == publication.AgentSandbox && q.OwnerID == "owner", nil
	}
	out, err := e.catalogued()
	if err != nil || out.Reason != "" || out.Partial || len(out.Projects) != 1 {
		t.Fatal(out, err)
	}
	want := Project{
		ProjectID:      second.ID(),
		WorkspaceID:    "workspace",
		Folder:         "/fixture/other",
		Revision:       handofffixture.Head,
		Provider:       task.Codex,
		Model:          "model",
		Effort:         "high",
		Sandbox:        "workspace-write",
		ApprovalPolicy: "never",
		ExpiresAt:      second.ExpiresAt,
		See:            true,
		Control:        true,
		Capabilities: task.Capabilities{
			Create:  true,
			Message: true,
		},
	}
	if out.Projects[0] != want || second.ID() == first.ID() || e.Reads != 0 {
		t.Fatal(out.Projects[0], e.Reads)
	}
}

func TestCatalogueSaysWhyItIsEmpty(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*engine)
		reason error
	}{
		"nothing listed": {func(e *engine) { e.Listed = []publication.Candidate{} }, domain.ErrAgentProject},
		"none covered": {func(e *engine) {
			e.Project = func(context.Context, publication.AgentProject) (bool, error) { return false, nil }
		}, domain.ErrAgentProject},
		"a folder refused for itself": {func(e *engine) {
			e.Project = func(context.Context, publication.AgentProject) (bool, error) { return false, domain.ErrIdentity }
		}, domain.ErrAgentProject},
		"no full access":   {func(e *engine) { e.ListFail = domain.ErrFullAccess }, domain.ErrFullAccess},
		"no fit workspace": {func(e *engine) { e.ListFail = domain.ErrAgentWorkspace }, domain.ErrAgentWorkspace},
	} {
		e := start(t)
		c.change(e)
		out, err := e.catalogued()
		if err != nil || len(out.Projects) != 0 || out.Reason != c.reason.Error() {
			t.Fatal(name, out, err)
		}
	}
}

// A Codex that is still being prepared is not a Codex with no project.
func TestCatalogueFailsUnderTheCodeOfWhatFailed(t *testing.T) {
	preparing := &domain.CodexFailure{Code: codex.AgentPreparing}
	for name, change := range map[string]func(*engine){
		"preparing": func(e *engine) { e.ListFail = preparing },
		"a folder that cannot be asked": func(e *engine) {
			e.Project = func(context.Context, publication.AgentProject) (bool, error) { return false, preparing }
		},
	} {
		e := start(t)
		change(e)
		stored := e.Bytes()
		if out, err := e.catalogued(); out != nil || !errors.Is(err, preparing) || string(stored) != string(e.Bytes()) || e.Codex.Sent() != 0 {
			t.Fatal(name, out, err)
		}
	}
}

// Only a further project that the caller may work in makes the answer partial.
func TestCatalogueFillsItsHundredWithWhatTheCallerMayWorkIn(t *testing.T) {
	for allowed, partial := range map[int]bool{
		1:   false,
		100: false,
		101: true,
	} {
		e := start(t)
		bound := e.Grant.Selection.Binding()
		for i := range 100 + allowed {
			bound.ProjectID, bound.Project.Path = fmt.Sprint(i), fmt.Sprintf("/fixture/%03d", i)
			bound.Project.GitCommonDirectory = bound.Project.Path + "/.git"
			bound.Writer = bound.Project
			e.Listed = append(e.Listed, handofffixture.Candidate(bound, e.Grant.ComputerGeneration, e.Grant.ExpiresAt))
		}
		e.Project = func(_ context.Context, q publication.AgentProject) (bool, error) {
			return q.Root >= "/fixture/100", nil
		}
		out, err := e.catalogued()
		if err != nil || out.Partial != partial || len(out.Projects) != min(allowed, 100) || out.Projects[0].Folder != "/fixture/100" {
			t.Fatal(allowed, out, err)
		}
	}
}

func TestCatalogueOffersNoStartWithoutTheMessageProof(t *testing.T) {
	e := start(t)
	first, _ := e.listed()
	first.Program.Message = codex.Witness{}
	e.Listed = []publication.Candidate{first}
	if out, err := e.catalogued(); err != nil || len(out.Projects) != 1 || out.Projects[0].Capabilities != (task.Capabilities{}) {
		t.Fatal(out, err)
	}
}

func TestALaunchThatMayNotStartAsksNoCodex(t *testing.T) {
	e := start(t)
	e.rights = task.HandoffRights{See: true}
	out, err := e.catalogued()
	if err != nil || len(out.Projects) != 0 || out.Reason != domain.ErrUnsupported.Error() || e.Lists != 0 {
		t.Fatal(out, err, e.Lists)
	}
}

// The caller is asked before Codex is looked for and again before the answer.
func TestCatalogueTellsNothingToACallerThatLeft(t *testing.T) {
	e := start(t)
	gone := false
	e.Listing = func(context.Context) { gone = true }
	caller := func(context.Context) error {
		if gone {
			return domain.ErrState
		}
		return nil
	}
	if out, err := e.call(caller).Catalogue(context.Background(), CatalogueQuery{}); out != nil || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(out, err)
	}
	e.Lists = 0
	if out, err := e.call(caller).Catalogue(context.Background(), CatalogueQuery{}); out != nil || !errors.Is(err, domain.ErrUnavailable) || e.Lists != 0 {
		t.Fatal(out, err, e.Lists)
	}
}

func TestCatalogueTellsTheControlsThatTheProgramProves(t *testing.T) {
	e := start(t)
	first, _ := e.listed()
	proof := codex.Witness{
		BaseSchemaSHA256: "base",
		SchemaSHA256:     "schema",
	}
	first.Program.Followup, first.Program.Interrupt = proof, proof
	e.Listed = []publication.Candidate{first}
	for rights, want := range map[task.HandoffRights]task.Capabilities{
		{
			See:     true,
			Control: true,
		}: {Create: true, Continue: true, Message: true, Cancel: true},
		{
			See:    true,
			Create: true,
		}: {Create: true},
	} {
		e.rights = rights
		if out, err := e.catalogued(); err != nil || len(out.Projects) != 1 || out.Projects[0].Capabilities != want {
			t.Fatal(rights, out, err)
		}
	}
}
