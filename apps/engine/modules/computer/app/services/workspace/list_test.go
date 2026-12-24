package workspace

import (
	"context"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestFilePolicyListDescriptorPreservesRestrictions(t *testing.T) {
	s, p, a, n, _, r := fixture(t)
	p.p.Grant.FilePolicy, a.a.FilePolicy = authority.RootScopedFiles, authority.RootScopedFiles
	a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
	if _, err := s.List(context.Background(), listRequest(r)); err != nil {
		t.Fatal(err)
	}
	d := n.listRequest.Workspace
	if d.FilePolicy != authority.RootScopedFiles || d.ExactFilePaths != nil || !slices.Equal(d.DeniedPaths, []string{"private"}) {
		t.Fatalf("lost list policy: %+v", d)
	}
}
