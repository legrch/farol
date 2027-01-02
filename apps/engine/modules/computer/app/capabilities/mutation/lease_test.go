package mutation

import (
	"context"
	"slices"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Pure app snapshots and port doubles; no actual mutation or filesystem IO.
func TestFilePolicyMutationDescriptorPreservesTaskRestrictions(t *testing.T) {
	for _, mode := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		f := newExecutionFixture(t)
		f.lease.a.FilePolicy, f.lease.p.Grant.FilePolicy = mode, mode
		f.lease.p.Grant.Workspaces[0].Mode = authority.Exact
		f.lease.p.Grant.Workspaces[0].Paths = []string{"/work/note.md"}
		f.lease.p.Grant.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
		f.lease.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/cache"}}
		f.native.run = func(ctx context.Context, r clientport.MutationRequest) (*mutation.Receipt, error) {
			d := r.Workspace
			if d.FilePolicy != mode || d.Root != "/work" || d.ApprovedRoot != (workspace.Root{
				Path:   "/work",
				Device: "7",
				Inode:  "2",
			}) || !slices.Equal(d.DeniedPaths, []string{"private", "cache"}) {
				t.Fatalf("lost task descriptor policy: %+v", d)
			}
			if err := r.BeforePublish(ctx); err != nil {
				return nil, err
			}
			return &mutation.Receipt{
				Operation:    "write",
				RelativePath: r.Operation.Path(),
				Bytes:        3,
				AfterSHA256:  writtenHash,
			}, nil
		}
		if out, err := execute(context.Background(), f.service, f.request); err != nil || out.Phase != "completed" {
			t.Fatalf("%+v %v", out, err)
		}
		if _, err := f.service.engine.current(context.Background(), "work", "other.md", nil, nil); err == nil {
			t.Fatal("exact mutation scope widened")
		}
	}
}

func TestFilePolicyMutationRefusesIncoherentSnapshotBeforeAdmission(t *testing.T) {
	for _, modes := range [][2]authority.FilePolicy{{authority.LegacyProtectedFiles, authority.RootScopedFiles}, {authority.RootScopedFiles, authority.LegacyProtectedFiles}, {"unknown", "unknown"}} {
		f := newExecutionFixture(t)
		f.lease.p.Grant.FilePolicy, f.lease.a.FilePolicy = modes[0], modes[1]
		if out, err := execute(context.Background(), f.service, f.request); out != nil || err == nil || f.store.admissions != 0 || f.native.calls != 0 {
			t.Fatal("incoherent mutation selection admitted")
		}
	}
}
