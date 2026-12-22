package workspace

import (
	"context"
	"github.com/legrch/farol/modules/computer/app/ports/store"
	"slices"
	"testing"

	"github.com/legrch/farol/modules/computer/domain/authority"
)

func TestFilePolicyReadDescriptorPreservesExactScopeAndRestrictions(t *testing.T) {
	for _, mode := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		s, p, a, n, _, r := fixture(t)
		p.p.Grant.FilePolicy, a.a.FilePolicy = mode, mode
		p.p.Grant.Workspaces[0].Mode = authority.Exact
		p.p.Grant.Workspaces[0].Paths = []string{"/work/readme"}
		p.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private", RestrictionSource: authority.OwnerRestrictionSource}}
		a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/cache"}}
		if _, err := s.Read(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		d := n.readRequest.Workspace
		if d.FilePolicy != mode || !slices.Equal(d.ExactFilePaths, []string{"readme"}) || !slices.Equal(d.DeniedPaths, []string{"private", "cache"}) || d.ApprovedRoot.Path != "/work" {
			t.Fatalf("lost policy/restrictions: %+v", d)
		}
		r.RelativePath = "other"
		if _, err := s.Read(context.Background(), r); err == nil || n.reads != 1 {
			t.Fatal("exact scope widened")
		}
	}
}

func TestFilePolicyReadRefusesIncoherentOrUnknownSelection(t *testing.T) {
	for _, modes := range [][2]authority.FilePolicy{{authority.LegacyProtectedFiles, authority.RootScopedFiles}, {authority.RootScopedFiles, authority.LegacyProtectedFiles}, {"unknown", "unknown"}} {
		s, p, a, n, _, r := fixture(t)
		p.p.Grant.FilePolicy, a.a.FilePolicy = modes[0], modes[1]
		if out, err := s.Read(context.Background(), r); err == nil || out != nil || n.reads != 0 {
			t.Fatal("incoherent selection reached native")
		}
	}
}

func TestFilePolicyReadModeChangeDuringIOCannotDisclose(t *testing.T) {
	for _, both := range []bool{false, true} {
		s, p, a, n, _, r := fixture(t)
		n.hook = func() {
			a.a.FilePolicy = authority.RootScopedFiles
			if both {
				p.p.Grant.FilePolicy = authority.RootScopedFiles
			}
		}
		out, err := s.Read(context.Background(), r)
		if out != nil || n.reads != 1 {
			t.Fatal("disclosed or retried old read")
		}
		expectFailure(t, err, "AUTHORITY_COMPUTER_MISMATCH", "computer-policy")
	}
}

type capturedBinding struct {
	*native
	value *[]byte
}

func (c capturedBinding) BindReadDiagnostic(r store.ReadRequest, value []byte) (string, error) {
	*c.value = append([]byte(nil), value...)
	return c.native.BindReadDiagnostic(r, value)
}

// The diagnostic binding is made over exactly these bytes of the admission.
func TestReadDiagnosticBindingInputBytes(t *testing.T) {
	const want = `{"WorkspaceID":"work","RelativePath":"a\u003cb\u003e\u0026c\u2028ж","AuthorityID":"grant","ComputerID":"computer","Identity":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":4},"ParticipantID":"critic","ComputerGeneration":3,"Mode":"subtree","Descriptor":{"FilePolicy":"","WorkspaceID":"work","Root":"/work","ApprovedRoot":{"Path":"/work","Device":"1","Inode":"2"},"DeniedPaths":null,"ExactFilePaths":null}}`
	_, p, a, n, c, r := fixture(t)
	var value []byte
	r.RelativePath = "a<b>&c\u2028ж"
	s := New(access{p: p, a: a}, capturedBinding{n, &value}, c)
	if _, err := diagnostic(s, r); err != nil {
		t.Fatal(err)
	}
	if string(value) != want {
		t.Fatalf("changed bytes: Binding %s", value)
	}
}
