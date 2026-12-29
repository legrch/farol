package task

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestResolveRequiresValidMatchingAuthority(t *testing.T) {
	s, _, a, _, _ := setup(task.Codex)
	q := ResolveQuery{Selection: request(task.Codex).Selection}
	if out, err := s.Resolve(ctx, q); err != nil || out.Binding != a.binding {
		t.Fatal(out, err)
	}
	q.Selection.WorkspaceID = "other"
	if out, err := s.Resolve(ctx, q); err != task.ErrIdentity || out != nil {
		t.Fatal(out, err)
	}
	q.Selection.WorkspaceID = a.binding.WorkspaceID
	a.binding.HostID = ""
	if out, err := s.Resolve(ctx, q); err != task.ErrIdentity || out != nil {
		t.Fatal(out, err)
	}
}
