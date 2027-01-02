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
	if _, err := s.ListEntries(context.Background(), listRequest(r)); err != nil {
		t.Fatal(err)
	}
	d := n.listRequest.Workspace
	if d.FilePolicy != authority.RootScopedFiles || d.ExactFilePaths != nil || !slices.Equal(d.DeniedPaths, []string{"private"}) {
		t.Fatalf("lost list policy: %+v", d)
	}
}

func TestListRevokedDescendantIsNotDisclosed(t *testing.T) {
	for _, store := range []string{"grant", "approval"} {
		t.Run(store, func(t *testing.T) {
			s, p, a, n, _, r := fixture(t)
			n.hook = func() {
				if store == "grant" {
					p.p.Grant.ExcludedPaths = []authority.Exclusion{{
						WorkspaceID:       "work",
						Path:              "/work/private",
						RestrictionSource: authority.OwnerRestrictionSource,
					}}
				} else {
					a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
				}
			}
			result, err := s.ListEntries(context.Background(), listRequest(r))
			if result != nil || n.lists != 1 {
				t.Fatal("disclosed/retried")
			}
			source := "owner-restriction"
			if store == "approval" {
				source = "computer-policy"
			}
			expectFailure(t, err, "AUTHORITY_PATH_DENIED", source)
		})
	}
}

func TestListReturnsIndependentCorrelatedOutput(t *testing.T) {
	s, _, _, n, _, r := fixture(t)
	n.list.Truncated = true
	result, err := s.ListEntries(context.Background(), listRequest(r))
	if err != nil {
		t.Fatal(err)
	}
	n.list.Entries[0] = "changed"
	if result.Entries[0] != "readme" || !result.Truncated || n.lists != 1 {
		t.Fatal("aliased/lost list output")
	}
}
