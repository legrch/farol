package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestCatalogueNamesTheOneGrantedProject(t *testing.T) {
	e := start(t)
	ask := func() *CatalogueResult {
		t.Helper()
		out, err := e.call(handofffixture.Allowed).Catalogue(context.Background(), CatalogueQuery{})
		if err != nil {
			t.Fatal(err)
		}
		if (out.Project == nil) != (out.Reason == task.ErrUnsupported.Error()) || out.Project != nil && out.Reason != "" {
			t.Fatal("a reason goes with no project, and only with that", out.Project, out.Reason)
		}
		return out
	}
	if out := ask(); out.Project == nil || out.Project.Folder != "/fixture/project" || out.Project.Revision != handofffixture.Head || !out.Project.Control || !out.Project.Capabilities.Create {
		t.Fatal(out.Project)
	}
	e.Grant.Control = false
	if out := ask(); out.Project == nil || out.Project.Control || out.Project.Capabilities != (task.Capabilities{}) {
		t.Fatal("capabilities without control", out.Project)
	}
	e.Grant.See = false
	if out := ask(); out.Project != nil {
		t.Fatal("a project without the right to see it", out.Project)
	}
	if _, err := e.call(func(context.Context) error { return task.ErrState }).Catalogue(context.Background(), CatalogueQuery{}); !errors.Is(err, task.ErrUnavailable) {
		t.Fatal(err)
	}
}
