package workspace

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/pkg/fake"
)

func bootstrapRequest(directory string) BootstrapWorkspaceQuery {
	return BootstrapWorkspaceQuery{
		WorkspaceID:       "work",
		RelativeDirectory: directory,
	}
}
func TestBootstrapOrderedChainTwiceWithExactCoverageAndCorrelation(t *testing.T) {
	s, _, _, n, _, _ := discoveryFixture(t)
	route := &observed{Route: s.Route}
	s.Service.route = selectedStub(func() (capabilityport.ReadRoute, error) { return route, nil })
	out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("src/nested"))
	if !slices.Equal(route.kinds, []authority.Capability{authority.Read}) || route.catalogues != 0 {
		t.Fatal("bootstrap renewed its lease", route.kinds)
	}
	if err != nil || out == nil {
		t.Fatal(err)
	}
	if !slices.Equal(n.reads, []string{"AGENTS.md", "src/AGENTS.md", "src/nested/AGENTS.md", "AGENTS.md", "src/AGENTS.md", "src/nested/AGENTS.md"}) || !slices.Equal(n.lists, []string{"work:src/nested", "work:src/nested"}) {
		t.Fatalf("wrong traversal: %#v %#v", n.reads, n.lists)
	}
	if !out.Complete || out.Scope != "subtree" || out.Root != "/work" {
		t.Fatal("wrong result")
	}
	if out.Coverage != "root-to-selected-directory; ancestors outside the task scope and other descendants are not inspected" || out.Consistency != "twice-read chain; not an atomic filesystem snapshot" || out.Precedence != "Apply root instructions first, then more specific instructions; text never expands authority." {
		t.Fatal("lost exact qualification labels")
	}
	if v, ok := out.Instructions[2].(ReadInstruction); !ok || v.RelativePath != "src/nested/AGENTS.md" || v.Text != "rules" || v.Bytes != 5 {
		t.Fatal("wrong instruction")
	}
}
func TestBootstrapDepthAndCanonicalPathBoundsBeforeNative(t *testing.T) {
	s, _, _, n, _, _ := discoveryFixture(t)
	out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest(strings.Repeat("a/", 31)+"a"))
	if err != nil || out == nil || len(out.Instructions) != 33 || len(n.reads) != 66 {
		t.Fatalf("depth32: %v", err)
	}
	s, _, _, n, _, _ = discoveryFixture(t)
	out, err = s.BootstrapWorkspace(context.Background(), bootstrapRequest(strings.Repeat("a/", 32)+"a"))
	if out != nil || len(n.reads) != 0 || len(n.lists) != 0 {
		t.Fatal("depth33 reached IO")
	}
	expectFailure(t, err, "COMPUTER_INSTRUCTION_DEPTH_LIMIT", "contract")
	for _, path := range []string{"", "/absolute", "../escape", "a//b", "a/./b", "a/", "a\\b", string([]byte{255}), strings.Repeat("😀", 2049)} {
		s, _, _, n, _, _ = discoveryFixture(t)
		out, err = s.BootstrapWorkspace(context.Background(), bootstrapRequest(path))
		if out != nil || len(n.reads) != 0 || len(n.lists) != 0 {
			t.Fatal("invalid directory reached IO")
		}
		expectFailure(t, err, "COMPUTER_PATH_INVALID", "task-grant")
	}
}
func TestBootstrapMissingUnavailableAndFatalRemainDistinct(t *testing.T) {
	for _, code := range []string{"WORKSPACE_NOT_FOUND", "AUTHORITY_PATH_DENIED", "WORKSPACE_PATH_REFUSED", "WORKSPACE_FILE_TOO_LARGE", "WORKSPACE_NOT_A_FILE", "WORKSPACE_NOT_TEXT", "AUTHORITY_EXPIRED", "AUTHORITY_TASK_MISMATCH", "WORKSPACE_RACE_DETECTED", "WORKSPACE_HELPER_FAILED", "WORKSPACE_ROOT_CHANGED", "WORKSPACE_REQUEST_CANCELLED"} {
		t.Run(code, func(t *testing.T) {
			s, _, _, n, _, _ := discoveryFixture(t)
			n.read = func(clientport.ReadParams) (*clientport.ReadResult, error) {
				return nil, authority.Fail(code, "native-workspace")
			}
			out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("."))
			switch code {
			case "WORKSPACE_NOT_FOUND":
				if err != nil || out == nil || !out.Complete || len(n.reads) != 2 {
					t.Fatal("absence lost")
				}
				if _, ok := out.Instructions[0].(MissingInstruction); !ok {
					t.Fatal("absence became unavailable")
				}
			case "AUTHORITY_PATH_DENIED", "WORKSPACE_PATH_REFUSED", "WORKSPACE_FILE_TOO_LARGE", "WORKSPACE_NOT_A_FILE", "WORKSPACE_NOT_TEXT":
				if err != nil || out == nil || out.Complete || len(n.reads) != 2 {
					t.Fatal("unavailability lost")
				}
				if v, ok := out.Instructions[0].(UnavailableInstruction); !ok || v.Code != code {
					t.Fatal("wrong unavailable code")
				}
			default:
				if out != nil || len(n.reads) != 1 {
					t.Fatal("fatal refusal continued or disclosed")
				}
				expectFailure(t, err, code, "native-workspace")
			}
		})
	}
}
func TestBootstrapFullReadShapeCannotBecomeInstructions(t *testing.T) {
	for _, change := range []func(*clientport.ReadResult){
		func(r *clientport.ReadResult) { r.Page = &workspace.Page{} }, func(r *clientport.ReadResult) { r.SHA256 = "" }, func(r *clientport.ReadResult) { r.SHA256 = strings.Repeat("A", 64) }, func(r *clientport.ReadResult) { r.Bytes = 7 }, func(r *clientport.ReadResult) { r.Text = string([]byte{255}); r.Bytes = 1 }, func(r *clientport.ReadResult) { r.Bytes = 256*1024 + 1 },
	} {
		s, _, _, n, _, _ := discoveryFixture(t)
		n.read = func(clientport.ReadParams) (*clientport.ReadResult, error) {
			out := &clientport.ReadResult{
				Text:             "rules",
				Bytes:            5,
				SHA256:           strings.Repeat("a", 64),
				Physical:         testWitness,
				ApprovedPhysical: testWitness,
			}
			change(out)
			return out, nil
		}
		out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("."))
		if out != nil || len(n.reads) != 1 {
			t.Fatal("malformed read collected/retried")
		}
		expectFailure(t, err, "COMPUTER_CONTRACT_INVALID", "contract")
	}
}
func TestBootstrapByteBudgetPerPassChargesRawBOMAndContinuesChain(t *testing.T) {
	s, _, _, n, _, _ := discoveryFixture(t)
	n.read = func(q clientport.ReadParams) (*clientport.ReadResult, error) {
		text := strings.Repeat("x", 65533)
		bytes := uint64(65536)
		if q.RelativePath != "AGENTS.md" {
			text = ""
			bytes = 3
		}
		return &clientport.ReadResult{
			Text:             text,
			Bytes:            bytes,
			SHA256:           strings.Repeat("a", 64),
			Physical:         testWitness,
			ApprovedPhysical: testWitness,
		}, nil
	}
	out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("a/b"))
	if err != nil || out == nil || out.Complete || len(n.reads) != 6 {
		t.Fatalf("budget: %v", err)
	}
	if v, ok := out.Instructions[0].(ReadInstruction); !ok || v.Bytes != 65536 {
		t.Fatal("exact byte ceiling or per-pass reset lost")
	}
	for _, instruction := range out.Instructions[1:] {
		v, ok := instruction.(UnavailableInstruction)
		if !ok || v.Code != "COMPUTER_INSTRUCTION_BYTE_LIMIT" {
			t.Fatal("overbudget text disclosed or chain stopped")
		}
	}
}
func TestBootstrapProjectedChangeDiscardsEntireCollection(t *testing.T) {
	for _, kind := range []string{"text", "raw bytes", "missing", "unavailable"} {
		t.Run(kind, func(t *testing.T) {
			s, _, _, n, _, _ := discoveryFixture(t)
			n.read = func(clientport.ReadParams) (*clientport.ReadResult, error) {
				v := &clientport.ReadResult{
					Text:             "rules",
					Bytes:            5,
					SHA256:           strings.Repeat("a", 64),
					Physical:         testWitness,
					ApprovedPhysical: testWitness,
				}
				if len(n.reads) == 2 {
					switch kind {
					case "text":
						v.Text = "newer"
					case "raw bytes":
						v.Bytes = 8
					case "missing":
						return nil, authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace")
					case "unavailable":
						return nil, authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace")
					}
				}
				return v, nil
			}
			out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("."))
			if out != nil || len(n.reads) != 2 || len(n.lists) != 1 {
				t.Fatal("changed chain disclosed/retried")
			}
			expectFailure(t, err, "COMPUTER_INSTRUCTIONS_CHANGED", "contract")
		})
	}
	// TS compares the projected instruction, not SHA256. Preserve that limit.
	s, _, _, n, _, _ := discoveryFixture(t)
	n.read = func(clientport.ReadParams) (*clientport.ReadResult, error) {
		digest := "a"
		if len(n.reads) == 2 {
			digest = "b"
		}
		return &clientport.ReadResult{
			Text:             "rules",
			Bytes:            5,
			SHA256:           strings.Repeat(digest, 64),
			Physical:         testWitness,
			ApprovedPhysical: testWitness,
		}, nil
	}
	if out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest(".")); err != nil || out == nil {
		t.Fatalf("invented digest comparison: %v", err)
	}
}
func TestBootstrapFinalContextAndCurrentOwnerGateDiscardInstructions(t *testing.T) {
	s, p, _, n, _, _ := discoveryFixture(t)
	calls := 0
	p.hook = func() {
		calls++
		if calls == 8 {
			p.p.Grant.Workspaces[0].Root = "/work/sub"
		}
	}
	out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("."))
	if out != nil || len(n.lists) != 2 {
		t.Fatal("changed final context disclosed")
	}
	expectFailure(t, err, "COMPUTER_WORKSPACE_CONTEXT_CHANGED", "contract")
	for _, test := range []struct {
		name   string
		code   string
		source string
		change func(*authorities, *approvals, *testClock, context.CancelFunc)
	}{
		{"revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, _ *approvals, _ *testClock, _ context.CancelFunc) { p.p = nil }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(_ *authorities, a *approvals, _ *testClock, _ context.CancelFunc) { a.a.Generation++ }},
		{"expiry", "AUTHORITY_EXPIRED", "task-grant", func(_ *authorities, _ *approvals, c *testClock, _ context.CancelFunc) { c.now = c.now.Add(time.Hour) }},
		{"cancel", "WORKSPACE_REQUEST_CANCELLED", "native-workspace", func(_ *authorities, _ *approvals, _ *testClock, cancel context.CancelFunc) { cancel() }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, c, _ := discoveryFixture(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			p.hook = func() {
				calls++
				if calls == 10 {
					test.change(p, a, c, cancel)
				}
			}
			out, err := s.BootstrapWorkspace(ctx, bootstrapRequest("."))
			if out != nil || len(n.reads) != 2 || len(n.lists) != 2 {
				t.Fatal("final owner gate lost")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
}
func TestDiscoverySubresponseCorrelationIsClosed(t *testing.T) {
	valid := directory{
		Root: "/work",
		ApprovedRoot: workspace.Root{
			Path:   "/work",
			Device: "1",
			Inode:  "2",
		},
		Scope: "subtree",
	}
	if !valid.valid(".") {
		t.Fatal("fixture directory")
	}
	for _, change := range []func(*directory){func(v *directory) { v.Scope = "exact" }, func(v *directory) { v.Root = "relative" }, func(v *directory) { v.ApprovedRoot.Inode = "x" }} {
		v := valid
		change(&v)
		if v.valid(".") {
			t.Fatal("foreign subresponse accepted")
		}
	}
	if valid.valid("../outside") || (*directory)(nil).valid(".") {
		t.Fatal("foreign subresponse accepted")
	}
}

// Every bootstrap read must report the same physical tree as the first
// inspection: a read from a temporarily swapped tree, a read without a
// witness, or a final inspection over a replaced ancestor is refused even
// when both passes saw identical instruction text.
func TestBootstrapBindsEveryReadToOnePhysicalTree(t *testing.T) {
	other := workspace.Root{
		Path:   "/work",
		Device: "1",
		Inode:  "99",
	}
	for _, kind := range []string{"swapped-read", "missing-witness", "swapped-ancestor-read", "final-ancestor"} {
		t.Run(kind, func(t *testing.T) {
			s, _, _, n, _, _ := discoveryFixture(t)
			n.read = func(clientport.ReadParams) (*clientport.ReadResult, error) {
				v := &clientport.ReadResult{
					Text:             "rules",
					Bytes:            5,
					SHA256:           strings.Repeat("a", 64),
					Physical:         testWitness,
					ApprovedPhysical: testWitness,
				}
				switch kind {
				case "swapped-read":
					v.Physical = other
				case "missing-witness":
					v.Physical, v.ApprovedPhysical = workspace.Root{}, workspace.Root{}
				case "swapped-ancestor-read":
					v.ApprovedPhysical = other
				}
				return v, nil
			}
			if kind == "final-ancestor" {
				n.list = func(q clientport.ListParams) (*clientport.ListResult, error) {
					b := &clientport.DirectoryBinding{
						RelativePath:     q.RelativePath,
						Root:             q.Workspace.Root,
						ApprovedRoot:     q.Workspace.ApprovedRoot,
						Physical:         testWitness,
						ApprovedPhysical: testWitness,
					}
					if len(n.lists) > 1 {
						b.ApprovedPhysical = other
					}
					return &clientport.ListResult{Binding: b}, nil
				}
			}
			out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("."))
			if out != nil {
				t.Fatal("instructions from another physical tree disclosed")
			}
			expectFailure(t, err, "COMPUTER_WORKSPACE_CONTEXT_CHANGED", "contract")
		})
	}
}

// inspected is a discovery fixture whose native checks answer binding, which a
// test changes before it asks.
func inspected(t *testing.T) (fixtureService, *authorities, *approvals, *discoveryNative, *clientport.DirectoryBinding) {
	t.Helper()
	s, p, a, n, _, _ := discoveryFixture(t)
	binding := &clientport.DirectoryBinding{
		Root: "/work",
		ApprovedRoot: workspace.Root{
			Path:   "/work",
			Device: "1",
			Inode:  "2",
		},
		Physical:         testWitness,
		ApprovedPhysical: testWitness,
	}
	binding.RelativePath = "."
	n.list = func(clientport.ListParams) (*clientport.ListResult, error) {
		return &clientport.ListResult{Binding: binding}, nil
	}
	return s, p, a, n, binding
}

func TestContextUsesCheckedDirectoryWithoutDisclosingItsEntries(t *testing.T) {
	s, p, _, n, binding := inspected(t)
	p.p.Grant.Workspaces[0].Root = "/work/src"
	p.p.Grant.ExcludedPaths = []authority.Exclusion{{
		WorkspaceID:       "work",
		Path:              "/work/src/secret",
		RestrictionSource: authority.OwnerRestrictionSource,
	}}
	binding.Root, binding.RelativePath = "/work/src", "nested"
	var asked clientport.ListParams
	n.list = func(q clientport.ListParams) (*clientport.ListResult, error) {
		asked = q
		return &clientport.ListResult{
			Binding:   binding,
			Entries:   []string{"private-directory-entry"},
			Truncated: true,
		}, nil
	}
	out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("nested"))
	if err != nil || out == nil {
		t.Fatalf("context: %v", err)
	}
	if out.Root != "/work/src" || out.ApprovedRoot.Path != "/work" || out.ApprovedRoot.Device != "1" || out.ApprovedRoot.Inode != "2" || out.Scope != "subtree" {
		t.Fatalf("wrong context: %#v", out)
	}
	if asked.RelativePath != "nested" || asked.Workspace.Root != "/work/src" || len(asked.Workspace.DeniedPaths) != 1 || asked.Workspace.DeniedPaths[0] != "secret" {
		t.Fatal("context bypassed list checks or lost narrowed descriptor")
	}
	binding.ApprovedRoot.Inode = "999"
	if out.ApprovedRoot.Inode != "2" {
		t.Fatal("context aliases native response")
	}
}

func TestContextRefusesAbsentOrUnavailableOwnersBeforeNative(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		source string
		change func(*authorities, *approvals, *BootstrapWorkspaceQuery)
	}{
		{"participant absent", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, _ *approvals, _ *BootstrapWorkspaceQuery) { p.p = nil }},
		{"participant unavailable", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store", func(p *authorities, _ *approvals, _ *BootstrapWorkspaceQuery) {
			p.err = errors.New("private diagnostic")
		}},
		{"approval absent", "COMPUTER_APPROVAL_NOT_FOUND", "computer-policy", func(_ *authorities, a *approvals, _ *BootstrapWorkspaceQuery) { a.a = nil }},
		{"approval unavailable", "COMPUTER_APPROVAL_STORE_UNAVAILABLE", "authority-store", func(_ *authorities, a *approvals, _ *BootstrapWorkspaceQuery) {
			a.err = errors.New("private diagnostic")
		}},
		{"invalid path", "COMPUTER_PATH_INVALID", "task-grant", func(_ *authorities, _ *approvals, r *BootstrapWorkspaceQuery) { r.RelativeDirectory = "../outside" }},
		{"missing workspace", "AUTHORITY_PATH_DENIED", "task-grant", func(_ *authorities, _ *approvals, r *BootstrapWorkspaceQuery) { r.WorkspaceID = "guessed" }},
		{"no list capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(_ *authorities, a *approvals, _ *BootstrapWorkspaceQuery) {
			a.a.Capabilities = []authority.Capability{authority.Read}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, _ := inspected(t)
			r := bootstrapRequest(".")
			test.change(p, a, &r)
			out, err := s.BootstrapWorkspace(context.Background(), r)
			if out != nil || len(n.lists) != 0 {
				t.Fatal("refused context reached native IO")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
}

func TestContextDiscardsCheckedRootAfterAuthorityChanges(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		source string
		change func(*authorities, *approvals)
	}{
		{"participant revoke", "COMPUTER_PARTICIPANT_NOT_FOUND", "authority-store", func(p *authorities, _ *approvals) { p.p = nil }},
		{"approval revoke", "COMPUTER_APPROVAL_NOT_FOUND", "computer-policy", func(_ *authorities, a *approvals) { a.a = nil }},
		{"generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(_ *authorities, a *approvals) { a.a.Generation++ }},
		{"ancestor replaced", "WORKSPACE_ROOT_CHANGED", "native-workspace", func(_ *authorities, a *approvals) { a.a.Workspaces[0].RootIdentity.Inode = "999" }},
		{"scope rebound", "AUTHORITY_PATH_DENIED", "task-grant", func(p *authorities, _ *approvals) { p.p.Grant.Workspaces[0].Root = "/work/other" }},
		{"descendant exclusion", "AUTHORITY_PATH_DENIED", "computer-policy", func(_ *authorities, a *approvals) {
			a.a.ExcludedPaths = []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, p, a, n, binding := inspected(t)
			n.list = func(clientport.ListParams) (*clientport.ListResult, error) {
				test.change(p, a)
				return &clientport.ListResult{Binding: binding}, nil
			}
			out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("."))
			if out != nil || len(n.lists) != 1 {
				t.Fatal("stale context disclosed")
			}
			expectFailure(t, err, test.code, test.source)
		})
	}
}

func TestContextPreservesNativeRefusalAndCancellation(t *testing.T) {
	for _, code := range []string{"WORKSPACE_NOT_FOUND", "WORKSPACE_PATH_REFUSED", "WORKSPACE_RACE_DETECTED", "WORKSPACE_ROOT_CHANGED", "WORKSPACE_REQUEST_CANCELLED"} {
		t.Run(code, func(t *testing.T) {
			s, _, _, n, _ := inspected(t)
			n.list = func(clientport.ListParams) (*clientport.ListResult, error) {
				return nil, &domain.AuthorityFailure{
					Code:   code,
					Source: "private-native-setting",
					Retry:  "never",
					Stage:  "root",
					Reason: "unsafe_root",
				}
			}
			out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("."))
			if out != nil {
				t.Fatal("native refusal became a context")
			}
			expectFailure(t, err, code, "native-workspace")
			// Only the catalogue keeps the diagnostic pair of a refused folder.
			var failure *domain.AuthorityFailure
			if !errors.As(err, &failure) || failure.Stage != "" || failure.Reason != "" {
				t.Fatalf("diagnostic kept: %v", err)
			}
		})
	}
	s, _, _, n, binding := inspected(t)
	ctx, cancel := context.WithCancel(context.Background())
	n.list = func(clientport.ListParams) (*clientport.ListResult, error) {
		cancel()
		return &clientport.ListResult{Binding: binding}, nil
	}
	out, err := s.BootstrapWorkspace(ctx, bootstrapRequest("."))
	if out != nil {
		t.Fatal("cancelled context disclosed")
	}
	expectFailure(t, err, "WORKSPACE_REQUEST_CANCELLED", "native-workspace")
}

func TestContextRequiresNativeBindingRatherThanPolicyMetadata(t *testing.T) {
	for _, test := range []struct {
		name   string
		code   string
		change func(*clientport.ListResult)
	}{
		{"missing response", "WORKSPACE_HELPER_FAILED", nil},
		{"missing native binding", "WORKSPACE_HELPER_FAILED", func(out *clientport.ListResult) { out.Binding = nil }},
		{"missing selected directory", "WORKSPACE_HELPER_FAILED", func(out *clientport.ListResult) { out.Binding.RelativePath = "" }},
		{"different selected directory", "WORKSPACE_ROOT_CHANGED", func(out *clientport.ListResult) { out.Binding.RelativePath = "other" }},
		{"malformed root", "WORKSPACE_HELPER_FAILED", func(out *clientport.ListResult) { out.Binding.Root = "relative" }},
		{"malformed inode", "WORKSPACE_HELPER_FAILED", func(out *clientport.ListResult) { out.Binding.ApprovedRoot.Inode = "not-an-inode" }},
		{"different root", "WORKSPACE_ROOT_CHANGED", func(out *clientport.ListResult) { out.Binding.Root = "/work/foreign" }},
		{"different ancestor", "WORKSPACE_HELPER_FAILED", func(out *clientport.ListResult) { out.Binding.ApprovedRoot.Path = "/" }},
		{"different device", "WORKSPACE_ROOT_CHANGED", func(out *clientport.ListResult) { out.Binding.ApprovedRoot.Device = "9" }},
		{"different inode", "WORKSPACE_ROOT_CHANGED", func(out *clientport.ListResult) { out.Binding.ApprovedRoot.Inode = "9" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			s, _, _, n, binding := inspected(t)
			n.list = func(clientport.ListParams) (*clientport.ListResult, error) {
				if test.change == nil {
					return nil, nil
				}
				out := &clientport.ListResult{Binding: binding}
				test.change(out)
				return out, nil
			}
			out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("."))
			if out != nil {
				t.Fatal("unverified context disclosed")
			}
			expectFailure(t, err, test.code, "native-workspace")
		})
	}
}

func TestContextExactScopeCannotBecomeDirectoryAuthority(t *testing.T) {
	s, p, _, n, _ := inspected(t)
	p.p.Grant.Workspaces[0].Mode = authority.Exact
	p.p.Grant.Workspaces[0].Paths = []string{"/work/AGENTS.md"}
	out, err := s.BootstrapWorkspace(context.Background(), bootstrapRequest("AGENTS.md"))
	if out != nil || len(n.lists) != 0 {
		t.Fatal("exact scope reached directory execution")
	}
	expectFailure(t, err, "AUTHORITY_PATH_DENIED", "task-grant")
}

// External policy/native doubles only; no filesystem evidence.
type contextContractNative struct {
	searchContractNative
	lists       int
	inspections int
	readErr     error
}

func contextContractBinding(relative string) *clientport.DirectoryBinding {
	live := workspace.Root{
		Path:   "/work",
		Device: "7",
		Inode:  "8",
	}
	return &clientport.DirectoryBinding{
		Root:         "/work",
		RelativePath: relative,
		ApprovedRoot: workspace.Root{
			Path:   "/work",
			Device: "1",
			Inode:  "2",
		},
		Physical:         live,
		ApprovedPhysical: live,
		WritableByOthers: true,
	}
}
func (n *contextContractNative) List(_ context.Context, r clientport.ListParams) (*clientport.ListResult, error) {
	n.lists++
	return &clientport.ListResult{Binding: contextContractBinding(r.RelativePath)}, n.err
}
func (n *contextContractNative) Inspect(_ context.Context, r clientport.ListParams) (*clientport.DirectoryBinding, error) {
	n.inspections++
	return contextContractBinding(r.RelativePath), n.err
}
func (n *contextContractNative) Read(context.Context, clientport.ReadParams) (*clientport.ReadResult, error) {
	if n.readErr != nil {
		return nil, n.readErr
	}
	live := workspace.Root{
		Path:   "/work",
		Device: "7",
		Inode:  "8",
	}
	return &clientport.ReadResult{
		Text:             "rules",
		Bytes:            5,
		SHA256:           "0000000000000000000000000000000000000000000000000000000000000000",
		Physical:         live,
		ApprovedPhysical: live,
	}, nil
}

func contextContractFixture(t *testing.T) (fixtureService, *contextContractNative) {
	t.Helper()
	_, _, access, _ := searchContractFixture(t)
	access.a.Capabilities = []authority.Capability{authority.List, authority.Read}
	access.p.Grant.Capabilities = []authority.Capability{authority.List, authority.Read}
	n := &contextContractNative{}
	service := fixed(n, fake.Clock{At: access.p.Grant.ExpiresAt.Add(-1e9)}, access)
	return service, n
}

func TestBootstrapMapsEveryInstructionVariantAndCompleteness(t *testing.T) {
	c, n := contextContractFixture(t)
	request := BootstrapWorkspaceQuery{
		WorkspaceID:       "work",
		RelativeDirectory: ".",
	}
	for _, test := range []struct {
		native   error
		want     Instruction
		complete bool
	}{
		{nil, ReadInstruction{
			RelativePath: "AGENTS.md",
			Text:         "rules",
			Bytes:        5,
		}, true},
		{authority.Fail("WORKSPACE_NOT_FOUND", "native-workspace"), MissingInstruction{RelativePath: "AGENTS.md"}, true},
		{authority.Fail("WORKSPACE_NOT_TEXT", "native-workspace"), UnavailableInstruction{
			RelativePath: "AGENTS.md",
			Code:         "WORKSPACE_NOT_TEXT",
		}, false},
	} {
		n.readErr = test.native
		out, err := c.BootstrapWorkspace(context.Background(), request)
		if err != nil || len(out.Instructions) != 1 || out.Instructions[0] != test.want || out.Complete != test.complete || out.Root != "/work" || out.ApprovedRoot != (workspace.Root{
			Path:   "/work",
			Device: "1",
			Inode:  "2",
		}) || out.Scope != "subtree" || out.Coverage == "" || out.Consistency == "" || out.Precedence == "" {
			t.Fatalf("%v: %+v %v", test.native, out, err)
		}
	}
	request.RelativeDirectory = "../outside"
	var failure *domain.WorkspaceFailure
	if out, err := c.BootstrapWorkspace(context.Background(), request); out != nil || !errors.As(workspace.Disclosed(err), &failure) || failure.Code != "COMPUTER_PATH_INVALID" {
		t.Fatal(out, err)
	}
}
