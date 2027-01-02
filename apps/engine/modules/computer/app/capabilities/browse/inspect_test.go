package browse

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

// Inspect measures the directory once, between the two approval reads, and
// discloses that measurement without enumerating it. A refused inspection
// reaches no directory and answers no result at all.
func TestInspectChecksWithoutListing(t *testing.T) {
	f := newFixture()
	native := &inspected{
		Folders:   f.native,
		approvals: &f.currentCalls,
	}
	f.service.native = native
	out, err := f.service.inspect(context.Background(), request().WorkspaceID, request().RelativePath)
	if err != nil || out == nil || out.Root != "/work" || out.RootIdentity != (authority.RootIdentity{
		Device: "56",
		Inode:  "78",
	}) || len(out.Entries) != 0 || out.Truncated || f.native.calls != 0 || f.currentCalls != 3 {
		t.Fatalf("%+v %v", out, err)
	}
	if !slices.Equal(native.at, []int{1}) {
		t.Fatal("approval reads before each inspection", native.at)
	}
	f = newFixture()
	native = &inspected{
		Folders:   f.native,
		approvals: &f.currentCalls,
	}
	f.service.native = native
	f.approval.Capabilities = nil
	out, err = f.service.inspect(context.Background(), request().WorkspaceID, request().RelativePath)
	if out != nil || native.at != nil || f.native.calls != 0 {
		t.Fatalf("refusal disclosed %+v or reached the directory %v", out, native.at)
	}
	assertFailure(t, nil, err, "AUTHORITY_CAPABILITY_DENIED")
}

// The inspection of a workspace root also answers its Git layout, read under
// the approval's history choice at the folder just measured. A layout that is
// not followed still passes without one; a root that is no longer that folder,
// or an ended request, answers nothing.
func TestInspectDiscoversTheRootsGitLayout(t *testing.T) {
	grant := authority.GitMetadata{
		GitDirectory:    "/work/.git",
		CommonDirectory: "/work/.git",
	}
	refused := func(code string) error { return authority.Fail(code, "native-workspace") }
	for name, row := range map[string]struct {
		found   *authority.GitMetadata
		err     error
		history bool
		code    string
	}{
		"a grant":             {found: &grant, history: true},
		"nothing to approve":  {history: false},
		"a layout refused":    {err: refused("WORKSPACE_PATH_REFUSED"), history: true},
		"a changed layout":    {err: refused("WORKSPACE_RACE_DETECTED"), history: true},
		"a swapped root":      {err: refused("WORKSPACE_ROOT_CHANGED"), history: true, code: "WORKSPACE_ROOT_CHANGED"},
		"an unexplained fail": {err: context.Canceled, history: true, code: context.Canceled.Error()},
	} {
		f := newFixture()
		f.approval.Workspaces[0].GitHistoryApproved = row.history
		native := &inspected{
			Folders:   f.native,
			approvals: &f.currentCalls,
			git:       row.found,
			gitErr:    row.err,
		}
		f.service.native = native
		out, err := f.service.inspect(context.Background(), request().WorkspaceID, request().RelativePath)
		want := gitAsk{
			root: workspace.Root{
				Path:   "/work",
				Device: "56",
				Inode:  "78",
			},
			history: row.history,
		}
		if !slices.Equal(native.asked, []gitAsk{want}) {
			t.Fatal(name, "asked", native.asked)
		}
		switch row.code {
		case "":
			if err != nil || out == nil || !reflect.DeepEqual(out.GitMetadata, row.found) {
				t.Fatal(name, out, err)
			}
		case context.Canceled.Error():
			if out != nil || !errors.Is(err, context.Canceled) {
				t.Fatal(name, out, err)
			}
		default:
			assertFailure(t, out, err, row.code)
		}
	}
}

// Neither a listing nor the inspection of a folder below the root reads Git.
func TestOnlyTheRootInspectionReadsGit(t *testing.T) {
	f := newFixture()
	native := &inspected{
		Folders:   f.native,
		approvals: &f.currentCalls,
	}
	f.service.native = native
	if _, err := f.service.directory(context.Background(), request(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.inspect(context.Background(), "work", "folder"); err != nil {
		t.Fatal(err)
	}
	if native.asked != nil {
		t.Fatal("read Git", native.asked)
	}
}

// inspected answers a measurement that differs from the approval record,
// notes how many approval reads preceded each inspection and scripts the Git
// discovery.
type inspected struct {
	clientport.Folders
	approvals *int
	at        []int
	git       *authority.GitMetadata
	gitErr    error
	asked     []gitAsk
	during    func()
}

type gitAsk struct {
	root    workspace.Root
	history bool
}

func (n *inspected) GitMetadata(_ context.Context, params clientport.GitMetadataParams) (*authority.GitMetadata, error) {
	root := params.Measured
	history := params.HistoryApproved

	n.asked = append(n.asked, gitAsk{root, history})
	return n.git, n.gitErr
}

func (n *inspected) Inspect(_ context.Context, r clientport.ListParams) (*clientport.DirectoryBinding, error) {
	n.at = append(n.at, *n.approvals)
	if n.during != nil {
		n.during()
	}
	return &clientport.DirectoryBinding{
		RelativePath: r.RelativePath,
		Root:         r.Workspace.Root,
		ApprovedRoot: r.Workspace.ApprovedRoot,
		ApprovedPhysical: workspace.Root{
			Path:   r.Workspace.Root,
			Device: "56",
			Inode:  "78",
		},
	}, nil
}

// The Git layout is a second read of the disk. It starts only while the lease
// is open and the approval that admitted the inspection still stands.
func TestInspectAsksAgainBeforeTheGitRead(t *testing.T) {
	cases := []struct {
		name   string
		code   string
		change func(*fixture)
	}{
		{"lease over", "AUTHORITY_EXPIRED", func(f *fixture) { f.clock.now = f.clock.now.Add(15 * time.Second) }},
		{"approval expired", "AUTHORITY_EXPIRED", func(f *fixture) { f.approval.ExpiresAt = f.clock.now }},
		{"approval withdrawn", "AUTHORITY_COMPUTER_MISMATCH", func(f *fixture) { f.approval.Capabilities = nil }},
		{"new generation", "AUTHORITY_COMPUTER_MISMATCH", func(f *fixture) { f.approval.Generation++ }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture()
			native := &inspected{
				Folders:   f.native,
				approvals: &f.currentCalls,
				during:    func() { tc.change(f) },
			}
			f.service.native = native
			out, err := f.service.inspect(context.Background(), request().WorkspaceID, request().RelativePath)
			if out != nil || len(native.asked) != 0 {
				t.Fatalf("answered %+v after %v Git reads", out, native.asked)
			}
			assertFailure(t, nil, err, tc.code)
		})
	}
}

// inspect is the reading of one directory without its entries.
func (s *reading) inspect(ctx context.Context, workspaceID, relativePath string) (*capabilityport.DirectoryRead, error) {
	return s.directory(ctx, directoryQuery{
		WorkspaceID:  workspaceID,
		RelativePath: relativePath,
	}, true)
}
