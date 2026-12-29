package workspace

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestDiagnosticBindingChangesWithGrantAndTarget(t *testing.T) {
	s, p, a, _, _, r := fixture(t)
	first, err := diagnostic(s, r)
	if err != nil {
		t.Fatal(err)
	}
	p.p.Grant.AuthorityID = "new-grant"
	second, err := diagnostic(s, r)
	if err != nil || first == second {
		t.Fatal("grant replacement did not change binding")
	}
	r.RelativePath = "another"
	third, err := diagnostic(s, r)
	if err != nil || second == third {
		t.Fatal("target replacement did not change binding")
	}
	a.a.Workspaces[0].RootIdentity.Inode = "3"
	fourth, err := diagnostic(s, r)
	if err != nil || fourth == third {
		t.Fatal("root replacement did not change binding")
	}
}

func TestChangedGrantExclusionKeepsItsOwnProvenance(t *testing.T) {
	s, p, _, n, _, request := fixture(t)
	p.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/cache", RestrictionSource: authority.ComputerApprovalSource}}
	n.hook = func() {
		p.p.Grant.ExcludedPaths = append(p.p.Grant.ExcludedPaths, authority.Exclusion{WorkspaceID: "work", Path: "/work/private", RestrictionSource: authority.OwnerRestrictionSource})
	}
	result, err := s.List(context.Background(), listRequest(request))
	if result != nil || n.lists != 1 {
		t.Fatal("disclosed or repeated listing")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "owner-restriction")
}
