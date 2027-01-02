package mutation

import (
	"context"
	"errors"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

func TestOwnerMutationApprovalGuardsBeforeAdmissionAndPublication(t *testing.T) {
	changes := map[string]func(*ownerFixture){
		"owner":            func(f *ownerFixture) { f.source.approval.OwnerID = "other" },
		"computer":         func(f *ownerFixture) { f.source.approval.ComputerID = "other" },
		"generation":       func(f *ownerFixture) { f.source.approval.Generation++ },
		"write access":     func(f *ownerFixture) { f.source.approval.Workspaces[0].Access = authority.ReadAccess },
		"write capability": func(f *ownerFixture) { f.source.approval.Capabilities = []authority.Capability{authority.Read} },
		"root identity":    func(f *ownerFixture) { f.source.approval.Workspaces[0].RootIdentity.Inode = "8" },
		"exclusion": func(f *ownerFixture) {
			f.source.approval.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/note.md"}}
		},
		"lease":          func(f *ownerFixture) { f.clock.now = f.clock.now.Add(15 * time.Second) },
		"renewed expiry": func(f *ownerFixture) { f.source.approval.ExpiresAt = f.source.approval.ExpiresAt.Add(time.Hour) },
	}
	for name, change := range changes {
		for _, stage := range []string{"before admission", "after admission", "native guard", "disclosure"} {
			t.Run(name+"/"+stage, func(t *testing.T) {
				f := newOwnerFixture(t)
				switch stage {
				case "before admission":
					change(&f)
				case "after admission":
					f.store.admitHook = func() { change(&f) }
				case "native guard", "disclosure":
					f.native.run = func(ctx context.Context, r clientport.MutationRequest) (*mutation.Receipt, error) {
						if stage == "native guard" {
							change(&f)
						}
						if err := r.BeforePublish(ctx); err != nil {
							return nil, err
						}
						if stage == "disclosure" {
							change(&f)
						}
						return &mutation.Receipt{
							Operation:    "write",
							RelativePath: "note.md",
							Bytes:        3,
							AfterSHA256:  writtenHash,
						}, nil
					}
				}
				out, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
				if out != nil || err == nil {
					t.Fatalf("revoked owner disclosed: %#v %v", out, err)
				}
				if stage == "before admission" && (f.store.admissions != 0 || f.native.calls != 0) {
					t.Fatal("unauthorized admission")
				}
				if stage == "after admission" && f.native.calls != 0 {
					t.Fatal("missed pre-dispatch guard")
				}
				if stage == "native guard" && f.store.record.Phase() != mutation.Failed {
					t.Fatal("guard refusal lost")
				}
				if stage == "disclosure" && f.store.record.Phase() != mutation.Completed {
					t.Fatal("lost known completion")
				}
				calls := f.native.calls
				_, _ = f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
				if calls != f.native.calls {
					t.Fatal("replayed after authority changed")
				}
			})
		}
	}
}

func TestOwnerMutationCurrentPortMustSettleExactlyOnce(t *testing.T) {
	for _, mode := range []string{"skip", "twice", "swallow", "late error", "mutated", "nil", "late callback"} {
		t.Run(mode, func(t *testing.T) {
			f := newOwnerFixture(t)
			var late func(*authority.Approval) error
			f.source.callback = func(inspect func(*authority.Approval) error) error {
				a := f.source.approval.Clone()
				switch mode {
				case "skip":
					return nil
				case "twice":
					_ = inspect(&a)
					_ = inspect(&a)
					return nil
				case "swallow":
					a.Generation++
					_ = inspect(&a)
					return nil
				case "late error":
					_ = inspect(&a)
					return errors.New("private store diagnostic")
				case "mutated":
					_ = inspect(&a)
					a.Generation++
					return nil
				case "nil":
					_ = inspect(nil)
					return nil
				case "late callback":
					late = inspect
					return nil
				}
				return nil
			}
			out, err := f.service.execute(context.Background(), f.request.WorkspaceID, f.request.Operation)
			if out != nil || err == nil || f.store.admissions != 0 || f.native.calls != 0 {
				t.Fatal("invalid owner callback admitted")
			}
			if late != nil && late(&f.source.approval) == nil {
				t.Fatal("late callback accepted")
			}
		})
	}
}
