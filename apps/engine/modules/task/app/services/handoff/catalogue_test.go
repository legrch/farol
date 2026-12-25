package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestCatalogueNamesTheOneGrantedProject(t *testing.T) {
	e := start(t)
	ask := func() *CatalogueResult {
		t.Helper()
		out, err := e.Catalogue(context.Background(), CatalogueQuery{Caller: allowed})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := ask(); out.Project == nil || out.Project.Folder != "/fixture/project" || out.Project.Revision != head || !out.Project.Control || !out.Project.Capabilities.Create {
		t.Fatal(out.Project)
	}
	e.grant.Control = false
	if out := ask(); out.Project == nil || out.Project.Control || out.Project.Capabilities != (task.Capabilities{}) {
		t.Fatal("capabilities without control", out.Project)
	}
	e.grant.See = false
	if out := ask(); out.Project != nil {
		t.Fatal("a project without the right to see it", out.Project)
	}
	if _, err := e.Catalogue(context.Background(), CatalogueQuery{Caller: func(context.Context) error { return task.ErrState }}); !errors.Is(err, task.ErrState) {
		t.Fatal(err)
	}
}
