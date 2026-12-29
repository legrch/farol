package workspace

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestContextExactScopeCannotBecomeDirectoryAuthority(t *testing.T) {
	s, p, _, n, _, r := contextFixture(t)
	p.p.Grant.Workspaces[0].Mode = authority.Exact
	p.p.Grant.Workspaces[0].Paths = []string{"/work/AGENTS.md"}
	r.RelativePath = "AGENTS.md"
	out, err := s.Context(context.Background(), r)
	if out != nil || n.lists != 0 {
		t.Fatal("exact scope reached directory execution")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "task-grant")
}
