package workspace

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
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

func (c capturedBinding) BindReadDiagnostic(r store.ReadRequest, value store.ReadDiagnosticSnapshot) (string, error) {
	*c.value = value
	return c.native.BindReadDiagnostic(r, value)
}

func TestReadDiagnosticRechecksAuthorityBeforeDisclosure(t *testing.T) {
	for _, revoked := range []bool{false, true} {
		s, _, approval, n, _, r := fixture(t)
		n.err = &authority.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: "target", Reason: "link_not_supported"}
		if revoked {
			n.hook = func() { approval.a.Capabilities = nil }
		}
		out, err := s.Read(context.Background(), r)
		if out != nil || n.reads != 1 {
			t.Fatal("unexpected disclosure or repeated read")
		}
		if revoked {
			expectFailure(t, err, "AUTHORITY_CAPABILITY_DENIED", "computer-policy")
			var failure *authority.Failure
			if !errors.As(err, &failure) || failure.Stage != "" || failure.Reason != "" {
				t.Fatalf("revoked diagnostic leaked: %v", err)
			}
		} else {
			var failure *authority.Failure
			if !errors.As(err, &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Stage != "target" || failure.Reason != "link_not_supported" {
				t.Fatalf("diagnostic lost: %v", err)
			}
		}
	}
}

func TestReadDiagnosticBindingFailurePreservesOriginalRefusal(t *testing.T) {
	s, _, _, n, _, request := fixture(t)
	n.err = &authority.Failure{Code: "WORKSPACE_PATH_REFUSED", Source: "native-workspace", Retry: "never", Stage: "target", Reason: "link_not_supported"}
	n.bindErr = errors.New("private binding failure")
	result, err := s.Read(context.Background(), request)
	var failure *authority.Failure
	if result != nil || !errors.As(err, &failure) || failure.Code != "WORKSPACE_PATH_REFUSED" || failure.Retry != "never" || failure.Stage != "" || failure.Reason != "" || failure.DiagnosticBinding != "" {
		t.Fatalf("original refusal changed or unbound detail leaked: %+v", failure)
	}
}

func TestReadBuildsNativeAuthorityAndIndependentResponse(t *testing.T) {
	s, p, a, n, _, r := fixture(t)
	p.p.Grant.Workspaces[0].Root = "/work/src"
	p.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/src/private", RestrictionSource: authority.OwnerRestrictionSource}}
	a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/src/cache"}}
	r.RelativePath = "readme"
	r.Range = &Range{Offset: 2, Length: 4}
	next := uint64(6)
	n.read = &storeport.ReadResponse{Text: "text", Bytes: 4, Page: &storeport.Page{Offset: 2, Size: 8, NextOffset: &next}}
	ctx := context.Background()
	result, err := s.Read(ctx, r)
	if err != nil {
		t.Fatal(err)
	}
	d := n.readRequest.Workspace
	if d.Root != "/work/src" || d.ApprovedRoot.Path != "/work" || d.ApprovedRoot.Device != "1" || d.ApprovedRoot.Inode != "2" || d.ExactFilePaths != nil || len(d.DeniedPaths) != 2 {
		t.Fatalf("wrong descriptor: %#v", d)
	}
	if n.ctx != ctx || n.reads != 1 || result.CallID != r.CallID || result.Generation != r.Generation || result.TurnID != r.TurnID || result.WorkspaceID != r.WorkspaceID || result.Page.NextOffset == n.read.Page.NextOffset {
		t.Fatal("lost correlation/context or aliased response")
	}
	if n.readRequest.Range.Offset != 2 || n.readRequest.Range.Length != 4 {
		t.Fatal("lost byte range")
	}
}

func TestNativeRefusalsRemainOneShot(t *testing.T) {
	for _, nativeErr := range []error{authority.Fail("WORKSPACE_ROOT_CHANGED", "native-workspace"), errors.New("private path/helper diagnostics")} {
		s, _, _, n, _, r := fixture(t)
		n.err = nativeErr
		result, err := s.Read(context.Background(), r)
		if result != nil || n.reads != 1 {
			t.Fatal("disclosed/retried")
		}
		code := "WORKSPACE_HELPER_FAILED"
		if _, ok := nativeErr.(*authority.Failure); ok {
			code = "WORKSPACE_ROOT_CHANGED"
		}
		expectFailure(t, err, code, "native-workspace")
	}
	s, _, _, n, _, r := fixture(t)
	n.read = nil
	result, err := s.Read(context.Background(), r)
	if result != nil {
		t.Fatal("nil success")
	}
	expectFailure(t, err, "WORKSPACE_HELPER_FAILED", "native-workspace")
}
