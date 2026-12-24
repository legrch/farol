package filesystem

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/port"
	storeport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"golang.org/x/sys/unix"
)

type searchFileOwnerDouble struct {
	fileOwnerDouble
	calls    int
	ctx      context.Context
	request  storeport.SearchRequest
	response *storeport.SearchResponse
	err      error
}

func (d *searchFileOwnerDouble) Search(ctx context.Context, request storeport.SearchRequest) (*storeport.SearchResponse, error) {
	d.calls++
	d.ctx, d.request = ctx, request
	return d.response, d.err
}

func TestPoliciesSearchPreservesSelectedProducer(t *testing.T) {
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		t.Run(string(policy), func(t *testing.T) {
			legacy, root := &searchFileOwnerDouble{}, &searchFileOwnerDouble{}
			owners := &Policies{LegacyRead: legacy, RootRead: root}
			chosen, unused := legacy, root
			if policy == authority.RootScopedFiles {
				chosen, unused = root, legacy
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request := storeport.SearchRequest{Workspace: storeport.Descriptor{FilePolicy: policy, Root: "/synthetic/work", ApprovedRoot: port.Root{Path: "/synthetic/work", Device: "1", Inode: "2"}, DeniedPaths: []string{"private"}, ExactFilePaths: []string{"selected"}}, RelativePath: "selected", Pattern: "Farol"}
			chosen.response = &storeport.SearchResponse{}
			result, err := owners.Search(ctx, request)
			if err != nil || result != chosen.response || chosen.calls != 1 || unused.calls != 0 || chosen.ctx != ctx || !reflect.DeepEqual(chosen.request, request) {
				t.Fatal("search lost policy, request, context or result")
			}
			chosen.err = errors.New("selected failure")
			if _, err := owners.Search(ctx, request); err != chosen.err || unused.calls != 0 {
				t.Fatal("search failure changed or fell back")
			}
		})
	}
}

func TestPoliciesSearchRefusesMissingCapabilityAndUnknownPolicy(t *testing.T) {
	unused := &searchFileOwnerDouble{}
	owners := &Policies{LegacyRead: &fileOwnerDouble{}, RootRead: unused}
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, "unknown"} {
		if _, err := owners.Search(context.Background(), storeport.SearchRequest{Workspace: storeport.Descriptor{FilePolicy: policy}}); err == nil {
			t.Fatal("missing capability or invalid policy accepted")
		}
	}
	if unused.calls != 0 {
		t.Fatal("refused search fell back")
	}
}

// Adapter routing doubles only; native descriptor/CAS evidence is separate.
type fileOwnerDouble struct {
	reads, lists, mutations int
	descriptor              storeport.Descriptor
	mutation                storeport.MutationRequest
}

type diagnosticPolicyDouble struct {
	fileOwnerDouble
	calls int
	binds int
	err   error
}

func (d *diagnosticPolicyDouble) AuthorizeReadDiagnostic(context.Context, storeport.ReadRequest) error {
	d.calls++
	return d.err
}
func (d *diagnosticPolicyDouble) BindReadDiagnostic(storeport.ReadRequest, storeport.ReadDiagnosticSnapshot) (string, error) {
	d.binds++
	return "test-binding", d.err
}

func TestDiagnosticPolicyUsesOnlySelectedFileOwner(t *testing.T) {
	legacy, root := &diagnosticPolicyDouble{}, &diagnosticPolicyDouble{}
	owners := &Policies{LegacyRead: legacy, RootRead: root}
	request := storeport.ReadRequest{Workspace: storeport.Descriptor{FilePolicy: authority.RootScopedFiles}, RelativePath: "note.md"}
	root.err = errors.New("refused")
	if err := owners.AuthorizeReadDiagnostic(context.Background(), request); err != root.err || root.calls != 1 || legacy.calls != 0 || root.reads != 0 {
		t.Fatal("wrong owner, fallback or file read")
	}
	if _, err := owners.BindReadDiagnostic(request, storeport.ReadDiagnosticSnapshot{AuthorityID: "grant"}); err != root.err || root.binds != 1 || legacy.binds != 0 || root.reads != 0 {
		t.Fatal("binding used the wrong owner, fallback or file read")
	}
}

type scratchFileOwnerDouble struct {
	fileOwnerDouble
	boundCalls int
	binding    mutation.ScratchCleanupBinding
}

func (d *scratchFileOwnerDouble) MutateScratch(_ context.Context, _ storeport.MutationRequest, binding mutation.ScratchCleanupBinding) (*storeport.MutationReceipt, error) {
	d.boundCalls++
	d.binding = binding
	return &storeport.MutationReceipt{}, nil
}

func TestScratchFileOwnerRequiresSelectedBoundProducer(t *testing.T) {
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		legacy, root := &scratchFileOwnerDouble{}, &scratchFileOwnerDouble{}
		owners := &Policies{LegacyMutation: legacy, RootMutation: root}
		request := storeport.MutationRequest{Workspace: storeport.MutationDescriptor{FilePolicy: policy}}
		binding := mutation.ScratchCleanupBinding{Directory: mutation.DirectoryIdentity{Device: "7", Inode: "12"}}
		if _, err := owners.MutateScratch(context.Background(), request, binding); err != nil {
			t.Fatal(err)
		}
		chosen, other := legacy, root
		if policy == authority.RootScopedFiles {
			chosen, other = root, legacy
		}
		if chosen.boundCalls != 1 || chosen.binding != binding || other.boundCalls != 0 || chosen.mutations != 0 {
			t.Fatal("wrong scratch producer")
		}
	}
	ordinary := &fileOwnerDouble{}
	owners := &Policies{LegacyMutation: ordinary}
	if _, err := owners.MutateScratch(context.Background(), storeport.MutationRequest{Workspace: storeport.MutationDescriptor{FilePolicy: authority.LegacyProtectedFiles}}, mutation.ScratchCleanupBinding{}); err == nil || ordinary.mutations != 0 {
		t.Fatal("fell back to generic mutation")
	}
}

func (d *fileOwnerDouble) Read(_ context.Context, r storeport.ReadRequest) (*storeport.ReadResponse, error) {
	d.reads++
	d.descriptor = r.Workspace
	return &storeport.ReadResponse{Text: "synthetic"}, nil
}
func (d *fileOwnerDouble) List(_ context.Context, r storeport.ListRequest) (*storeport.ListResponse, error) {
	d.lists++
	d.descriptor = r.Workspace
	return &storeport.ListResponse{}, nil
}
func (d *fileOwnerDouble) Mutate(_ context.Context, r storeport.MutationRequest) (*storeport.MutationReceipt, error) {
	d.mutations++
	d.mutation = r
	return &storeport.MutationReceipt{}, nil
}

func TestPoliciesSelectSameCapturedModeWithoutDroppingRestrictions(t *testing.T) {
	for _, mode := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		legacy, root := &fileOwnerDouble{}, &fileOwnerDouble{}
		owners := &Policies{LegacyRead: legacy, RootRead: root, LegacyMutation: legacy, RootMutation: root}
		d := storeport.Descriptor{FilePolicy: mode, Root: "/synthetic/work", ApprovedRoot: port.Root{Path: "/synthetic/work", Device: "1", Inode: "2"}, DeniedPaths: []string{"private"}, ExactFilePaths: []string{"selected"}}
		if _, err := owners.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: "selected"}); err != nil {
			t.Fatal(err)
		}
		if _, err := owners.List(context.Background(), storeport.ListRequest{Workspace: d, RelativePath: "."}); err != nil {
			t.Fatal(err)
		}
		md := storeport.MutationDescriptor{FilePolicy: mode, Root: d.Root, ApprovedRoot: d.ApprovedRoot, DeniedPaths: d.DeniedPaths, WriteDeniedPaths: []string{"readonly"}}
		r := storeport.MutationRequest{Workspace: md, Operation: mutation.Write{RelativePath: "selected", Content: "synthetic"}, BeforePublish: func(context.Context) error { return nil }}
		if _, err := owners.Mutate(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		chosen, unused := legacy, root
		if mode == authority.RootScopedFiles {
			chosen, unused = root, legacy
		}
		if chosen.reads != 1 || chosen.lists != 1 || chosen.mutations != 1 || unused.reads+unused.lists+unused.mutations != 0 || !reflect.DeepEqual(chosen.descriptor, d) || !reflect.DeepEqual(chosen.mutation.Workspace, md) || chosen.mutation.BeforePublish == nil || !reflect.DeepEqual(chosen.mutation.Operation, r.Operation) {
			t.Fatal("policy route fell back or lost the original descriptor/guard")
		}
	}
}

func TestPoliciesUnknownPolicyNeverTouchesAProducer(t *testing.T) {
	d := &fileOwnerDouble{}
	owners := &Policies{LegacyRead: d, RootRead: d, LegacyMutation: d, RootMutation: d}
	if _, err := owners.Read(context.Background(), storeport.ReadRequest{Workspace: storeport.Descriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown read policy accepted")
	}
	if _, err := owners.List(context.Background(), storeport.ListRequest{Workspace: storeport.Descriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown list policy accepted")
	}
	if _, err := owners.Mutate(context.Background(), storeport.MutationRequest{Workspace: storeport.MutationDescriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown mutation policy accepted")
	}
	if d.reads+d.lists+d.mutations != 0 {
		t.Fatal("unknown policy reached a producer")
	}
	if _, err := NewPolicies("../invalid"); err == nil {
		t.Fatal("invalid trusted home accepted")
	}
}

// routedOwner has every optional file capability and records which ran.
type routedOwner struct {
	fileOwnerDouble
	ran []string
}

func (d *routedOwner) Inspect(context.Context, storeport.ListRequest) (*storeport.DirectoryBinding, error) {
	d.ran = append(d.ran, "inspect")
	return nil, nil
}
func (d *routedOwner) Search(context.Context, storeport.SearchRequest) (*storeport.SearchResponse, error) {
	d.ran = append(d.ran, "search")
	return nil, nil
}
func (d *routedOwner) AuthorizeReadDiagnostic(context.Context, storeport.ReadRequest) error {
	d.ran = append(d.ran, "authorize")
	return nil
}
func (d *routedOwner) BindReadDiagnostic(storeport.ReadRequest, storeport.ReadDiagnosticSnapshot) (string, error) {
	d.ran = append(d.ran, "bind")
	return "", nil
}
func (d *routedOwner) ReadScratch(context.Context, storeport.ReadRequest, storeport.ScratchReadBinding) (*storeport.ReadResponse, error) {
	d.ran = append(d.ran, "readscratch")
	return nil, nil
}
func (d *routedOwner) ListScratch(context.Context, storeport.ListRequest, storeport.ScratchReadBinding) (*storeport.ListResponse, error) {
	d.ran = append(d.ran, "listscratch")
	return nil, nil
}
func (d *routedOwner) SearchScratch(context.Context, storeport.SearchRequest, storeport.ScratchReadBinding) (*storeport.SearchResponse, error) {
	d.ran = append(d.ran, "searchscratch")
	return nil, nil
}
func (d *routedOwner) MutateScratch(context.Context, storeport.MutationRequest, mutation.ScratchCleanupBinding) (*storeport.MutationReceipt, error) {
	d.ran = append(d.ran, "mutatescratch")
	return nil, nil
}
func (d *routedOwner) CreateStagedScratch(context.Context, storeport.MutationRequest, int, port.Root) (*storeport.MutationReceipt, error) {
	d.ran = append(d.ran, "createstaged")
	return nil, nil
}
func (d *routedOwner) RemoveEmptyScratch(context.Context, storeport.ScratchCleanupRequest) error {
	d.ran = append(d.ran, "removeempty")
	return nil
}
func (d *routedOwner) RemoveScratchFile(context.Context, storeport.ScratchFileCleanupRequest) error {
	d.ran = append(d.ran, "removefile")
	return nil
}

// Every optional capability runs on the producer of the request's
// file policy. An unknown policy and a missing capability fail with that
// capability's own code and never reach the other policy's producer.
func TestPoliciesRouteEveryCapabilityByPolicy(t *testing.T) {
	ctx := context.Background()
	read := func(p authority.FilePolicy) storeport.ReadRequest {
		return storeport.ReadRequest{Workspace: storeport.Descriptor{FilePolicy: p}}
	}
	list := func(p authority.FilePolicy) storeport.ListRequest {
		return storeport.ListRequest{Workspace: storeport.Descriptor{FilePolicy: p}}
	}
	search := func(p authority.FilePolicy) storeport.SearchRequest {
		return storeport.SearchRequest{Workspace: storeport.Descriptor{FilePolicy: p}}
	}
	write := func(p authority.FilePolicy) storeport.MutationRequest {
		return storeport.MutationRequest{Workspace: storeport.MutationDescriptor{FilePolicy: p}}
	}
	const helper, request = "WORKSPACE_HELPER_FAILED (native-workspace)", "WORKSPACE_INVALID_REQUEST (file-policy)"
	calls := map[string]struct {
		missing string
		call    func(*Policies, authority.FilePolicy) error
	}{
		"inspect": {helper, func(o *Policies, p authority.FilePolicy) error {
			_, err := o.Inspect(ctx, list(p))
			return err
		}},
		"search": {helper, func(o *Policies, p authority.FilePolicy) error {
			_, err := o.Search(ctx, search(p))
			return err
		}},
		"authorize": {helper, func(o *Policies, p authority.FilePolicy) error {
			return o.AuthorizeReadDiagnostic(ctx, read(p))
		}},
		"bind": {helper, func(o *Policies, p authority.FilePolicy) error {
			_, err := o.BindReadDiagnostic(read(p), storeport.ReadDiagnosticSnapshot{})
			return err
		}},
		"readscratch": {helper, func(o *Policies, p authority.FilePolicy) error {
			_, err := o.ReadScratch(ctx, read(p), storeport.ScratchReadBinding{})
			return err
		}},
		"listscratch": {helper, func(o *Policies, p authority.FilePolicy) error {
			_, err := o.ListScratch(ctx, list(p), storeport.ScratchReadBinding{})
			return err
		}},
		"searchscratch": {helper, func(o *Policies, p authority.FilePolicy) error {
			_, err := o.SearchScratch(ctx, search(p), storeport.ScratchReadBinding{})
			return err
		}},
		"mutatescratch": {request, func(o *Policies, p authority.FilePolicy) error {
			_, err := o.MutateScratch(ctx, write(p), mutation.ScratchCleanupBinding{})
			return err
		}},
		"createstaged": {request, func(o *Policies, p authority.FilePolicy) error {
			_, err := o.CreateStagedScratch(ctx, write(p), 1, port.Root{})
			return err
		}},
		"removeempty": {request, func(o *Policies, p authority.FilePolicy) error {
			return o.RemoveEmptyScratch(ctx, storeport.ScratchCleanupRequest{Workspace: write(p).Workspace})
		}},
		"removefile": {request, func(o *Policies, p authority.FilePolicy) error {
			return o.RemoveScratchFile(ctx, storeport.ScratchFileCleanupRequest{Workspace: write(p).Workspace})
		}},
	}
	for name, c := range calls {
		for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
			legacy, root := &routedOwner{}, &routedOwner{}
			chosen, other := legacy, root
			if policy == authority.RootScopedFiles {
				chosen, other = root, legacy
			}
			owners := &Policies{LegacyRead: legacy, RootRead: root, LegacyMutation: legacy, RootMutation: root}
			if err := c.call(owners, policy); err != nil || len(chosen.ran) != 1 || chosen.ran[0] != name || len(other.ran) != 0 {
				t.Fatal(name, policy, err, chosen.ran, other.ran)
			}
			if err := c.call(owners, "unknown"); err == nil || err.Error() != request || len(chosen.ran) != 1 || len(other.ran) != 0 {
				t.Fatal(name, "unknown policy", err)
			}
			// The selected producer lacks the capability; the other has it.
			plain := &fileOwnerDouble{}
			owners = &Policies{LegacyRead: plain, RootRead: other, LegacyMutation: plain, RootMutation: other}
			if policy == authority.RootScopedFiles {
				owners = &Policies{LegacyRead: other, RootRead: plain, LegacyMutation: other, RootMutation: plain}
			}
			if err := c.call(owners, policy); err == nil || err.Error() != c.missing || len(other.ran) != 0 || plain.reads+plain.lists+plain.mutations != 0 {
				t.Fatal(name, policy, "missing capability", err, other.ran)
			}
		}
		for _, owners := range []*Policies{nil, {}} {
			if err := c.call(owners, authority.LegacyProtectedFiles); err == nil {
				t.Fatal(name, "absent producer accepted")
			}
		}
	}
}

// Policy-only synthetic paths: these tests never open agent stores. Physical
// identity, no-follow, authority and mutation checks retain their own suites.
func TestAgentStoresFollowDescriptorPolicy(t *testing.T) {
	const home = "/Users/example"
	for _, store := range []string{".codex", ".claude", ".Codex", ".CLAUDE"} {
		t.Run(store, func(t *testing.T) {
			for _, root := range []string{home, "/Users", home + "/" + store, home + "/" + store + "/worktrees/task/repo"} {
				p, err := New(home).parsePolicy(storeport.Descriptor{Root: root})
				if err != nil {
					t.Fatalf("approved root %s refused: %v", root, err)
				}
				relative := "config.toml"
				if root == home {
					relative = store + "/config.toml"
				}
				if root == "/Users" {
					relative = "example/" + store + "/config.toml"
				}
				if p.denies(strings.Split(relative, "/")) || !p.permitsFile(relative) {
					t.Fatalf("agent store unexpectedly denied at %s", root)
				}
			}
		})
	}
}

func TestAgentStoreExplicitExclusionsAndExactFileScopesRemain(t *testing.T) {
	const home = "/Users/example"
	for _, store := range []string{".codex", ".claude"} {
		t.Run(store, func(t *testing.T) {
			d := storeport.Descriptor{Root: home, DeniedPaths: []string{store}}
			p, err := New(home).parsePolicy(d)
			if err != nil {
				t.Fatal(err)
			}
			if !p.denies([]string{strings.ToUpper(store), "session.jsonl"}) {
				t.Fatal("explicit normalized exclusion lost")
			}
			d = storeport.Descriptor{Root: home + "/" + store, DeniedPaths: []string{"private"}, ExactFilePaths: []string{"selected.txt"}}
			p, err = New(home).parsePolicy(d)
			if err != nil {
				t.Fatal(err)
			}
			if !p.denies([]string{"private", "value"}) || !p.permitsFile("selected.txt") || p.permitsFile("other.txt") {
				t.Fatal("descriptor scope widened")
			}
			d.ExactFilePaths = []string{}
			p, err = New(home).parsePolicy(d)
			if err != nil || p.permitsFile("selected.txt") {
				t.Fatal("empty exact-file grant widened", err)
			}
		})
	}
}

func TestAgentStoreChangePreservesOtherMandatoryStores(t *testing.T) {
	const home = "/Users/example"
	w := New(home)
	p, err := w.parsePolicy(storeport.Descriptor{Root: home})
	if err != nil {
		t.Fatal(err)
	}
	for _, store := range []string{".ssh", ".AWS", ".gnupg", "Library/Keychains"} {
		if !p.denies(strings.Split(store+"/value", "/")) {
			t.Fatal("mandatory denial lost", store)
		}
		_, err := w.parsePolicy(storeport.Descriptor{Root: home + "/" + store + "/.codex"})
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

// Pure synthetic path policy only. Native filesystem cases have separate names.
func TestRepositoryConfigPureOrdinaryRoots(t *testing.T) {
	const home = "/Users/example"
	w := New(home)
	for _, root := range []string{"/repo", home + "/code/repo", home + "/code/repo/.NPMRC", home + "/code/repo/.npmrc/child", home + "grown"} {
		p, err := w.parsePolicy(storeport.Descriptor{Root: root})
		if err != nil {
			t.Fatal(root, err)
		}
		var denied []string
		for _, parts := range p.denied {
			denied = append(denied, strings.Join(parts, "/"))
		}
		want := ".env,.ssh,.aws,.gnupg,.git,.git-credentials,.netrc,.pypirc,.docker/config.json,.kube/config,Library/Keychains"
		if strings.Join(denied, ",") != want {
			t.Fatal("root mandatory list changed beyond .npmrc", denied)
		}
		for _, relative := range []string{".npmrc", ".NPMRC", "nested/.npmrc"} {
			if p.denies(strings.Split(relative, "/")) || !p.permitsFile(relative) {
				t.Fatal("ordinary repository config denied", root, relative)
			}
		}
	}
}

func TestRepositoryConfigPureHomeAndExclusions(t *testing.T) {
	const home = "/Users/example"
	w := New(home)
	for _, root := range []string{home, "/Users", "/USERS/EXAMPLE"} {
		p, err := w.parsePolicy(storeport.Descriptor{Root: root})
		if err != nil {
			t.Fatal(err)
		}
		prefix := ""
		if root == "/Users" {
			prefix = "EXAMPLE/"
		}
		if !p.denies(strings.Split(prefix+".NPMRC", "/")) || p.denies(strings.Split(prefix+"code/repo/.npmrc", "/")) {
			t.Fatal("HOME-only denial misplaced", root)
		}
	}
	for _, root := range []string{home + "/.npmrc", "/USERS/EXAMPLE/.NPMRC", home + "/.NPMRC/child/repo"} {
		_, err := w.parsePolicy(storeport.Descriptor{Root: root})
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
	for _, exclusion := range []string{".npmrc", "nested/.NPMRC", "nested"} {
		p, err := w.parsePolicy(storeport.Descriptor{Root: "/repo", DeniedPaths: []string{exclusion}, ExactFilePaths: []string{exclusion}})
		if err != nil || !p.denies(strings.Split(strings.ToUpper(exclusion), "/")) {
			t.Fatal("exact-file scope bypassed exclusion", exclusion, err)
		}
	}
}

func TestRepositoryConfigPureMutationPolicy(t *testing.T) {
	m := &Mutable{home: "/Users/example"} // No syscall adapter selected.
	d := storeport.MutationDescriptor{Root: "/Users/example/code/repo"}
	for _, path := range []string{".npmrc", "nested/.NPMRC"} {
		if err := m.policy(d, path); err != nil {
			t.Fatal("repository mutation blanket-denied", err)
		}
		for _, writeOnly := range []bool{false, true} {
			excluded := d
			if writeOnly {
				excluded.WriteDeniedPaths = []string{strings.ToUpper(path)}
			} else {
				excluded.DeniedPaths = []string{strings.ToUpper(path)}
			}
			expectCode(t, m.policy(excluded, path), "WORKSPACE_PATH_REFUSED")
		}
	}
	d.Root = "/Users/example"
	expectCode(t, m.policy(d, ".NPMRC"), "WORKSPACE_PATH_REFUSED")
	d.Root = "/Users"
	expectCode(t, m.policy(d, "EXAMPLE/.npmrc"), "WORKSPACE_PATH_REFUSED")
	for _, path := range []string{".git/config", "nested/.GIT/config", ".ssh/config"} {
		d.Root = "/repo"
		expectCode(t, m.policy(d, path), "WORKSPACE_PATH_REFUSED")
	}
}

// Native tests require a separate Lead grant. Pure runs use an anchored name
// selection excluding every TestRepositoryConfigNative case. Fixtures use a
// synthetic HOME under a disposable approved root, never owner HOME or profiles.
func repositoryConfigNativeFixture(t *testing.T) (storeport.Descriptor, string, string) {
	t.Helper()
	d := fixture(t)
	home := filepath.Join(d.Root, "home")
	repo := filepath.Join(home, "code", "repo")
	if err := os.MkdirAll(repo, 0700); err != nil {
		t.Fatal(err)
	}
	return d, home, repo
}

func repositoryConfigNativeMutation(d storeport.Descriptor, op mutation.Operation) storeport.MutationRequest {
	return storeport.MutationRequest{Workspace: storeport.MutationDescriptor{WorkspaceID: d.WorkspaceID, Root: d.Root, ApprovedRoot: d.ApprovedRoot, DeniedPaths: d.DeniedPaths},
		Operation: op, BeforePublish: func(context.Context) error { return nil }, WithPublication: func(_ context.Context, publish func() error) error { return publish() }} // Synthetic lease double, not admission proof.
}

func repositoryConfigNativeRefused(t *testing.T, home string, d storeport.Descriptor, path string) {
	t.Helper()
	w, m := New(home), NewMutable(home)
	read, err := w.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: path})
	if read != nil {
		t.Fatal("refused config disclosed response")
	}
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	for _, op := range []mutation.Operation{
		mutation.Write{RelativePath: path, Content: "blocked"},
		mutation.Edit{RelativePath: path, ExpectedSHA256: payloadHash([]byte("synthetic-marker\n")), Edits: []mutation.TextEdit{{OldText: "synthetic", NewText: "blocked"}}},
	} {
		receipt, err := m.Mutate(context.Background(), repositoryConfigNativeMutation(d, op))
		if receipt != nil {
			t.Fatal("refused config returned mutation receipt")
		}
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	}
}

func TestRepositoryConfigNativeHomeExclusionsAndAliases(t *testing.T) {
	d, home, repo := repositoryConfigNativeFixture(t)
	put(t, d, "home/.npmrc", []byte("synthetic-marker\n"))
	put(t, d, "home/code/repo/.npmrc", []byte("synthetic-marker\n"))
	for _, selected := range []struct{ root, path string }{{d.Root, "home/.NPMRC"}, {home, ".npmrc"}, {repo, ".npmrc"}} {
		target := d
		target.Root = selected.root
		if selected.root == repo {
			target.DeniedPaths = []string{".NPMRC"}
		}
		repositoryConfigNativeRefused(t, home, target, selected.path)
		searched, err := New(home).Search(context.Background(), storeport.SearchRequest{Workspace: target, RelativePath: selected.path, Pattern: "synthetic-marker"})
		if searched != nil {
			t.Fatal("refused config search disclosed response")
		}
		expectCode(t, err, "WORKSPACE_PATH_REFUSED")
		listed, err := New(home).List(context.Background(), storeport.ListRequest{Workspace: target, RelativePath: "."})
		if err != nil || slices.Contains(listed.Entries, ".npmrc") {
			t.Fatal("protected/excluded file listed", err)
		}
	}
	target := d
	target.Root = filepath.Join(home, ".npmrc")
	_, err := New(home).List(context.Background(), storeport.ListRequest{Workspace: target, RelativePath: "."})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	if err := os.Remove(target.Root); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".NPMRC", "child", "repo"), 0700); err != nil {
		t.Fatal(err)
	}
	target.Root = filepath.Join(home, ".NPMRC", "child", "repo")
	repositoryConfigNativeRefused(t, home, target, "config.txt")
}

func TestRepositoryConfigNativeLinksAndRootReplacement(t *testing.T) {
	d, home, repo := repositoryConfigNativeFixture(t)
	put(t, d, "home/.npmrc", []byte("synthetic-marker\n"))
	if err := os.Symlink(filepath.Join(home, ".npmrc"), filepath.Join(repo, ".npmrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(home, ".npmrc"), filepath.Join(repo, "hard.npmrc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(repo, "alias")); err != nil {
		t.Fatal(err)
	}
	d.Root = repo
	for _, path := range []string{".npmrc", "hard.npmrc", "alias/.npmrc"} {
		repositoryConfigNativeRefused(t, home, d, path)
	}
	// Bind to the repo itself before replacing that approved object.
	d.ApprovedRoot = port.Root{Path: repo}
	var info unix.Stat_t
	if err := unix.Lstat(repo, &info); err != nil {
		t.Fatal(err)
	}
	d.ApprovedRoot.Device, d.ApprovedRoot.Inode = strconv.FormatUint(uint64(info.Dev), 10), strconv.FormatUint(uint64(info.Ino), 10)
	if err := os.Rename(repo, repo+"-retained"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	// The replacement directory at the approved path is the workspace now;
	// it has no .npmrc, and the retained original is never reached.
	_, err := New(home).Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: ".npmrc"})
	expectCode(t, err, "WORKSPACE_NOT_FOUND")
}

// Reads/lists use real disposable filesystem descriptors. Mutation cases use the
// existing explicitly labelled syscall model: they are not native-write evidence.
func TestRootFilePolicyReadsAndListsApprovedNames(t *testing.T) {
	d := fixture(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root, authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{".env", ".npmrc", ".git-credentials", ".netrc"} {
		put(t, d, name, []byte("SYNTHETIC_OWNER_APPROVED\n"))
		got, err := w.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: name})
		if err != nil || got.Text != "SYNTHETIC_OWNER_APPROVED\n" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	listed, err := w.List(context.Background(), storeport.ListRequest{Workspace: d, RelativePath: "."})
	if err != nil || listed.Truncated {
		t.Fatal(err)
	}
	for _, name := range []string{".env", ".npmrc", ".git-credentials", ".netrc"} {
		if !slices.Contains(listed.Entries, name) {
			t.Fatalf("approved name hidden: %s", name)
		}
	}
	for _, dir := range []string{".ssh", ".git", ".codex", ".claude"} {
		if err := os.Mkdir(filepath.Join(d.Root, dir), 0700); err != nil {
			t.Fatal(err)
		}
		put(t, d, dir+"/fixture", []byte("SYNTHETIC\n"))
		if _, err := w.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: dir + "/fixture"}); err != nil {
			t.Fatal(dir, err)
		}
	}
	// Existing persisted callers do not silently acquire the new semantics.
	legacy := d
	legacy.FilePolicy = authority.LegacyProtectedFiles
	_, err = New(d.Root).Read(context.Background(), storeport.ReadRequest{Workspace: legacy, RelativePath: ".env"})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
}

func TestRootFilePolicyStillEnforcesExplicitScopeAndPhysicalBoundary(t *testing.T) {
	d := fixture(t)
	d.FilePolicy = authority.RootScopedFiles
	w, err := NewWithFilePolicy(d.Root, authority.RootScopedFiles)
	if err != nil {
		t.Fatal(err)
	}
	put(t, d, ".env", []byte("SYNTHETIC\n"))
	d.DeniedPaths = []string{".env"}
	_, err = w.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: ".env"})
	expectCode(t, err, "WORKSPACE_PATH_REFUSED")
	d.DeniedPaths = nil
	d.ExactFilePaths = []string{"other"}
	if _, err = w.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: ".env"}); err == nil {
		t.Fatal("exact-file scope widened")
	}
	d.ExactFilePaths = nil
	for _, name := range []string{"../outside", "/outside", "nested/../.env"} {
		if _, err = w.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: name}); err == nil {
			t.Fatalf("invalid path accepted: %s", name)
		}
	}
	if err := os.Symlink(".env", filepath.Join(d.Root, "link")); err != nil {
		t.Fatal(err)
	}
	if _, err = w.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: "link"}); err == nil {
		t.Fatal("unsandboxed File API followed a link")
	}
	// A stale saved pair is diagnostic only; links stay refused above.
	d.ApprovedRoot.Inode = "0"
	if _, err = w.Read(context.Background(), storeport.ReadRequest{Workspace: d, RelativePath: ".env"}); err != nil {
		t.Fatalf("stale saved identity refused: %v", err)
	}
}

func TestRootFilePolicyRejectsUnknownSelection(t *testing.T) {
	if _, err := NewWithFilePolicy("/home/test", "full-access-typo"); err == nil {
		t.Fatal("unknown policy accepted")
	}
	if _, err := NewMutableWithFilePolicy("/home/test", "full-access-typo"); err == nil {
		t.Fatal("unknown mutable policy accepted")
	}
	if _, err := NewWithFilePolicy("../home", authority.RootScopedFiles); err == nil {
		t.Fatal("invalid host accepted")
	}
}

func TestRootFilePolicyMutationPreservesCASAndPublicationGuard(t *testing.T) {
	for _, name := range []string{".env", ".npmrc", ".git-credentials"} {
		t.Run(name, func(t *testing.T) {
			m, f := fakeMutable()
			m.filePolicy = authority.RootScopedFiles
			request := fakeRequest(mutation.Write{RelativePath: name, Content: "SYNTHETIC\n"})
			request.Workspace.FilePolicy = authority.RootScopedFiles
			if _, err := m.Mutate(context.Background(), request); err != nil {
				t.Fatal(err)
			}
			if string(f.work.children[name].data) != "SYNTHETIC\n" {
				t.Fatal("approved name not written")
			}
			request.Operation = mutation.Edit{RelativePath: name, ExpectedSHA256: fmt.Sprintf("%x", sha256.Sum256([]byte("SYNTHETIC\n"))), Edits: []mutation.TextEdit{{OldText: "SYNTHETIC", NewText: "EDITED"}}}
			if _, err := m.Mutate(context.Background(), request); err != nil {
				t.Fatal(err)
			}
			before := string(f.work.children[name].data)
			if _, err := m.Mutate(context.Background(), request); err == nil {
				t.Fatal("stale edit accepted")
			}
			if string(f.work.children[name].data) != before {
				t.Fatal("stale edit changed bytes")
			}
		})
	}
	for _, reason := range []string{"write-exclusion", "no-guard"} {
		t.Run(reason, func(t *testing.T) {
			m, f := fakeMutable()
			m.filePolicy = authority.RootScopedFiles
			request := fakeRequest(mutation.Write{RelativePath: ".env", Content: "SYNTHETIC"})
			request.Workspace.FilePolicy = authority.RootScopedFiles
			switch reason {
			case "write-exclusion":
				request.Workspace.WriteDeniedPaths = []string{".env"}
			case "no-guard":
				request.BeforePublish = nil
			}
			if _, err := m.Mutate(context.Background(), request); err == nil {
				t.Fatal("mutation guard bypassed")
			}
			if f.swaps != 0 || f.links != 0 {
				t.Fatal("refused operation published")
			}
		})
	}
}

func TestRootFilePolicyAllowsGitNamesButNotExplicitDeniedMetadata(t *testing.T) {
	m, _ := fakeMutable()
	m.filePolicy = authority.RootScopedFiles
	d := fakeRequest(mutation.Write{}).Workspace
	d.FilePolicy = authority.RootScopedFiles
	for _, path := range []string{".git/config", "nested/.git/config", ".ssh/key"} {
		if err := m.policy(d, path); err != nil {
			t.Fatal(path, err)
		}
	}
	d.WriteDeniedPaths = []string{".git"}
	if err := m.policy(d, ".git/config"); err == nil {
		t.Fatal("explicit metadata denial removed")
	}
	legacy, _ := fakeMutable()
	if err := legacy.policy(fakeRequest(mutation.Write{}).Workspace, "nested/.git/config"); err == nil {
		t.Fatal("legacy metadata protection changed")
	}
	m.filePolicy = authority.FilePolicy(strings.Repeat("?", 2))
	if err := m.policy(d, "ordinary"); err == nil {
		t.Fatal("invalid constructor state accepted")
	}
}

// Pure parsing coverage is deliberately separate from the TestRootFilePolicy*
// tests that open real descriptors. These do not claim native file access.
func TestRootFilePolicyParsesNamesWithoutImplicitExclusions(t *testing.T) {
	for _, root := range []string{"/owner/home", "/owner/home/.ssh", "/repo"} {
		w, err := NewWithFilePolicy("/owner/home", authority.RootScopedFiles)
		if err != nil {
			t.Fatal(err)
		}
		p, err := w.parsePolicy(storeport.Descriptor{FilePolicy: authority.RootScopedFiles, Root: root})
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{".env", ".env.production", ".npmrc", ".ssh/key", ".git/config", ".codex/config.toml", ".claude/settings.json"} {
			if p.denies(strings.Split(name, "/")) || !p.permitsFile(name) {
				t.Fatalf("%s/%s silently excluded", root, name)
			}
		}
	}
}

func TestRootFilePolicyParsesOnlyExplicitRestrictions(t *testing.T) {
	w, _ := NewWithFilePolicy("/owner/home", authority.RootScopedFiles)
	p, err := w.parsePolicy(storeport.Descriptor{FilePolicy: authority.RootScopedFiles, Root: "/repo", DeniedPaths: []string{".env", "private", "private"}, ExactFilePaths: []string{".npmrc"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.denied) != 2 || !p.denies([]string{".ENV"}) || !p.denies([]string{"private", "data"}) || p.denies([]string{".npmrc"}) || !p.permitsFile(".npmrc") || p.permitsFile("ordinary") {
		t.Fatal("explicit denial/exact scope was weakened or duplicated")
	}
	for _, bad := range []string{"../other", "/other", "./other"} {
		if _, err := w.parsePolicy(storeport.Descriptor{FilePolicy: authority.RootScopedFiles, Root: "/repo", DeniedPaths: []string{bad}}); err == nil {
			t.Fatal("bad policy path accepted")
		}
	}
}

func TestRootFilePolicyConstructorAndDescriptorMustMatch(t *testing.T) {
	for _, selected := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		w, err := NewWithFilePolicy("/owner/home", selected)
		if err != nil {
			t.Fatal(err)
		}
		for _, descriptor := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles, "unknown"} {
			_, err := w.parsePolicy(storeport.Descriptor{FilePolicy: descriptor, Root: "/repo"})
			if (err == nil) != (selected == descriptor) {
				t.Fatal("constructor silently reinterpreted descriptor policy", selected, descriptor, err)
			}
			m, _ := fakeMutable()
			m.filePolicy = selected
			d := fakeRequest(mutation.Write{}).Workspace
			d.FilePolicy = descriptor
			if err := m.policy(d, "ordinary"); (err == nil) != (selected == descriptor) {
				t.Fatal("mutation constructor silently reinterpreted descriptor policy", selected, descriptor, err)
			}
		}
	}
}
