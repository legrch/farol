package boot

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/computer/domain/mutation"
)

type searchFileOwnerDouble struct {
	fileOwnerDouble
	calls    int
	ctx      context.Context
	request  port.SearchRequest
	response *port.SearchResponse
	err      error
}

func (d *searchFileOwnerDouble) Search(ctx context.Context, request port.SearchRequest) (*port.SearchResponse, error) {
	d.calls++
	d.ctx, d.request = ctx, request
	return d.response, d.err
}

func TestComputerFileOwnersSearchPreservesSelectedProducer(t *testing.T) {
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		t.Run(string(policy), func(t *testing.T) {
			legacy, root := &searchFileOwnerDouble{}, &searchFileOwnerDouble{}
			owners := &computerFileOwners{legacyRead: legacy, rootRead: root}
			chosen, unused := legacy, root
			if policy == authority.RootScopedFiles {
				chosen, unused = root, legacy
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			request := port.SearchRequest{Workspace: port.Descriptor{FilePolicy: policy, Root: "/synthetic/work", ApprovedRoot: port.Root{Path: "/synthetic/work", Device: "1", Inode: "2"}, DeniedPaths: []string{"private"}, ExactFilePaths: []string{"selected"}}, RelativePath: "selected", Pattern: "Farol"}
			chosen.response = &port.SearchResponse{}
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

func TestComputerFileOwnersSearchRefusesMissingCapabilityAndUnknownPolicy(t *testing.T) {
	unused := &searchFileOwnerDouble{}
	owners := &computerFileOwners{legacyRead: &fileOwnerDouble{}, rootRead: unused}
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, "unknown"} {
		if _, err := owners.Search(context.Background(), port.SearchRequest{Workspace: port.Descriptor{FilePolicy: policy}}); err == nil {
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
	descriptor              port.Descriptor
	mutation                port.MutationRequest
}

type diagnosticPolicyDouble struct {
	fileOwnerDouble
	calls int
	binds int
	err   error
}

func (d *diagnosticPolicyDouble) AuthorizeReadDiagnostic(context.Context, port.ReadRequest) error {
	d.calls++
	return d.err
}
func (d *diagnosticPolicyDouble) BindReadDiagnostic(port.ReadRequest, []byte) (string, error) {
	d.binds++
	return "test-binding", d.err
}

func TestDiagnosticPolicyUsesOnlySelectedFileOwner(t *testing.T) {
	legacy, root := &diagnosticPolicyDouble{}, &diagnosticPolicyDouble{}
	owners := &computerFileOwners{legacyRead: legacy, rootRead: root}
	request := port.ReadRequest{Workspace: port.Descriptor{FilePolicy: authority.RootScopedFiles}, RelativePath: "note.md"}
	root.err = errors.New("refused")
	if err := owners.AuthorizeReadDiagnostic(context.Background(), request); err != root.err || root.calls != 1 || legacy.calls != 0 || root.reads != 0 {
		t.Fatal("wrong owner, fallback or file read")
	}
	if _, err := owners.BindReadDiagnostic(request, []byte("snapshot")); err != root.err || root.binds != 1 || legacy.binds != 0 || root.reads != 0 {
		t.Fatal("binding used the wrong owner, fallback or file read")
	}
}

type scratchFileOwnerDouble struct {
	fileOwnerDouble
	boundCalls int
	binding    mutation.ScratchCleanupBinding
}

func (d *scratchFileOwnerDouble) MutateScratch(_ context.Context, _ port.MutationRequest, binding mutation.ScratchCleanupBinding) (*port.MutationReceipt, error) {
	d.boundCalls++
	d.binding = binding
	return &port.MutationReceipt{}, nil
}

func TestScratchFileOwnerRequiresSelectedBoundProducer(t *testing.T) {
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		legacy, root := &scratchFileOwnerDouble{}, &scratchFileOwnerDouble{}
		owners := &computerFileOwners{legacyMutation: legacy, rootMutation: root}
		request := port.MutationRequest{Workspace: port.MutationDescriptor{FilePolicy: policy}}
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
	owners := &computerFileOwners{legacyMutation: ordinary}
	if _, err := owners.MutateScratch(context.Background(), port.MutationRequest{Workspace: port.MutationDescriptor{FilePolicy: authority.LegacyProtectedFiles}}, mutation.ScratchCleanupBinding{}); err == nil || ordinary.mutations != 0 {
		t.Fatal("fell back to generic mutation")
	}
}

func (d *fileOwnerDouble) Read(_ context.Context, r port.ReadRequest) (*port.ReadResponse, error) {
	d.reads++
	d.descriptor = r.Workspace
	return &port.ReadResponse{Text: "synthetic"}, nil
}
func (d *fileOwnerDouble) List(_ context.Context, r port.ListRequest) (*port.ListResponse, error) {
	d.lists++
	d.descriptor = r.Workspace
	return &port.ListResponse{}, nil
}
func (d *fileOwnerDouble) Mutate(_ context.Context, r port.MutationRequest) (*port.MutationReceipt, error) {
	d.mutations++
	d.mutation = r
	return &port.MutationReceipt{}, nil
}

func TestComputerFileOwnersSelectSameCapturedModeWithoutDroppingRestrictions(t *testing.T) {
	for _, mode := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		legacy, root := &fileOwnerDouble{}, &fileOwnerDouble{}
		owners := &computerFileOwners{legacyRead: legacy, rootRead: root, legacyMutation: legacy, rootMutation: root}
		d := port.Descriptor{FilePolicy: mode, Root: "/synthetic/work", ApprovedRoot: port.Root{Path: "/synthetic/work", Device: "1", Inode: "2"}, DeniedPaths: []string{"private"}, ExactFilePaths: []string{"selected"}}
		if _, err := owners.Read(context.Background(), port.ReadRequest{Workspace: d, RelativePath: "selected"}); err != nil {
			t.Fatal(err)
		}
		if _, err := owners.List(context.Background(), port.ListRequest{Workspace: d, RelativePath: "."}); err != nil {
			t.Fatal(err)
		}
		md := port.MutationDescriptor{FilePolicy: mode, Root: d.Root, ApprovedRoot: d.ApprovedRoot, DeniedPaths: d.DeniedPaths, WriteDeniedPaths: []string{"readonly"}}
		r := port.MutationRequest{Workspace: md, Operation: mutation.Write{RelativePath: "selected", Content: "synthetic"}, BeforePublish: func(context.Context) error { return nil }}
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

func TestComputerFileOwnersUnknownPolicyNeverTouchesAProducer(t *testing.T) {
	d := &fileOwnerDouble{}
	owners := &computerFileOwners{legacyRead: d, rootRead: d, legacyMutation: d, rootMutation: d}
	if _, err := owners.Read(context.Background(), port.ReadRequest{Workspace: port.Descriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown read policy accepted")
	}
	if _, err := owners.List(context.Background(), port.ListRequest{Workspace: port.Descriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown list policy accepted")
	}
	if _, err := owners.Mutate(context.Background(), port.MutationRequest{Workspace: port.MutationDescriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown mutation policy accepted")
	}
	if d.reads+d.lists+d.mutations != 0 {
		t.Fatal("unknown policy reached a producer")
	}
	if _, err := newComputerFileOwners("../invalid"); err == nil {
		t.Fatal("invalid trusted home accepted")
	}
}

// routedOwner has every optional file capability and records which ran.
type routedOwner struct {
	fileOwnerDouble
	ran []string
}

func (d *routedOwner) Inspect(context.Context, port.ListRequest) (*port.DirectoryBinding, error) {
	d.ran = append(d.ran, "inspect")
	return nil, nil
}
func (d *routedOwner) Search(context.Context, port.SearchRequest) (*port.SearchResponse, error) {
	d.ran = append(d.ran, "search")
	return nil, nil
}
func (d *routedOwner) AuthorizeReadDiagnostic(context.Context, port.ReadRequest) error {
	d.ran = append(d.ran, "authorize")
	return nil
}
func (d *routedOwner) BindReadDiagnostic(port.ReadRequest, []byte) (string, error) {
	d.ran = append(d.ran, "bind")
	return "", nil
}
func (d *routedOwner) ReadScratch(context.Context, port.ReadRequest, port.ScratchReadBinding) (*port.ReadResponse, error) {
	d.ran = append(d.ran, "readscratch")
	return nil, nil
}
func (d *routedOwner) ListScratch(context.Context, port.ListRequest, port.ScratchReadBinding) (*port.ListResponse, error) {
	d.ran = append(d.ran, "listscratch")
	return nil, nil
}
func (d *routedOwner) SearchScratch(context.Context, port.SearchRequest, port.ScratchReadBinding) (*port.SearchResponse, error) {
	d.ran = append(d.ran, "searchscratch")
	return nil, nil
}
func (d *routedOwner) MutateScratch(context.Context, port.MutationRequest, mutation.ScratchCleanupBinding) (*port.MutationReceipt, error) {
	d.ran = append(d.ran, "mutatescratch")
	return nil, nil
}
func (d *routedOwner) CreateStagedScratch(context.Context, port.MutationRequest, int, port.Root) (*port.MutationReceipt, error) {
	d.ran = append(d.ran, "createstaged")
	return nil, nil
}
func (d *routedOwner) RemoveEmptyScratch(context.Context, port.ScratchCleanupRequest) error {
	d.ran = append(d.ran, "removeempty")
	return nil
}
func (d *routedOwner) RemoveScratchFile(context.Context, port.ScratchFileCleanupRequest) error {
	d.ran = append(d.ran, "removefile")
	return nil
}

// P10d pin. Every optional capability runs on the producer of the request's
// file policy. An unknown policy and a missing capability fail with that
// capability's own code and never reach the other policy's producer.
func TestComputerFileOwnersRouteEveryCapabilityByPolicy(t *testing.T) {
	ctx := context.Background()
	read := func(p authority.FilePolicy) port.ReadRequest {
		return port.ReadRequest{Workspace: port.Descriptor{FilePolicy: p}}
	}
	list := func(p authority.FilePolicy) port.ListRequest {
		return port.ListRequest{Workspace: port.Descriptor{FilePolicy: p}}
	}
	search := func(p authority.FilePolicy) port.SearchRequest {
		return port.SearchRequest{Workspace: port.Descriptor{FilePolicy: p}}
	}
	write := func(p authority.FilePolicy) port.MutationRequest {
		return port.MutationRequest{Workspace: port.MutationDescriptor{FilePolicy: p}}
	}
	const helper, request = "WORKSPACE_HELPER_FAILED (native-workspace)", "WORKSPACE_INVALID_REQUEST (file-policy)"
	calls := map[string]struct {
		missing string
		call    func(*computerFileOwners, authority.FilePolicy) error
	}{
		"inspect": {helper, func(o *computerFileOwners, p authority.FilePolicy) error {
			_, err := o.Inspect(ctx, list(p))
			return err
		}},
		"search": {helper, func(o *computerFileOwners, p authority.FilePolicy) error {
			_, err := o.Search(ctx, search(p))
			return err
		}},
		"authorize": {helper, func(o *computerFileOwners, p authority.FilePolicy) error {
			return o.AuthorizeReadDiagnostic(ctx, read(p))
		}},
		"bind": {helper, func(o *computerFileOwners, p authority.FilePolicy) error {
			_, err := o.BindReadDiagnostic(read(p), nil)
			return err
		}},
		"readscratch": {helper, func(o *computerFileOwners, p authority.FilePolicy) error {
			_, err := o.ReadScratch(ctx, read(p), port.ScratchReadBinding{})
			return err
		}},
		"listscratch": {helper, func(o *computerFileOwners, p authority.FilePolicy) error {
			_, err := o.ListScratch(ctx, list(p), port.ScratchReadBinding{})
			return err
		}},
		"searchscratch": {helper, func(o *computerFileOwners, p authority.FilePolicy) error {
			_, err := o.SearchScratch(ctx, search(p), port.ScratchReadBinding{})
			return err
		}},
		"mutatescratch": {request, func(o *computerFileOwners, p authority.FilePolicy) error {
			_, err := o.MutateScratch(ctx, write(p), mutation.ScratchCleanupBinding{})
			return err
		}},
		"createstaged": {request, func(o *computerFileOwners, p authority.FilePolicy) error {
			_, err := o.CreateStagedScratch(ctx, write(p), 1, port.Root{})
			return err
		}},
		"removeempty": {request, func(o *computerFileOwners, p authority.FilePolicy) error {
			return o.RemoveEmptyScratch(ctx, port.ScratchCleanupRequest{Workspace: write(p).Workspace})
		}},
		"removefile": {request, func(o *computerFileOwners, p authority.FilePolicy) error {
			return o.RemoveScratchFile(ctx, port.ScratchFileCleanupRequest{Workspace: write(p).Workspace})
		}},
	}
	for name, c := range calls {
		for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
			legacy, root := &routedOwner{}, &routedOwner{}
			chosen, other := legacy, root
			if policy == authority.RootScopedFiles {
				chosen, other = root, legacy
			}
			owners := &computerFileOwners{legacyRead: legacy, rootRead: root, legacyMutation: legacy, rootMutation: root}
			if err := c.call(owners, policy); err != nil || len(chosen.ran) != 1 || chosen.ran[0] != name || len(other.ran) != 0 {
				t.Fatal(name, policy, err, chosen.ran, other.ran)
			}
			if err := c.call(owners, "unknown"); err == nil || err.Error() != request || len(chosen.ran) != 1 || len(other.ran) != 0 {
				t.Fatal(name, "unknown policy", err)
			}
			// The selected producer lacks the capability; the other has it.
			plain := &fileOwnerDouble{}
			owners = &computerFileOwners{legacyRead: plain, rootRead: other, legacyMutation: plain, rootMutation: other}
			if policy == authority.RootScopedFiles {
				owners = &computerFileOwners{legacyRead: other, rootRead: plain, legacyMutation: other, rootMutation: plain}
			}
			if err := c.call(owners, policy); err == nil || err.Error() != c.missing || len(other.ran) != 0 || plain.reads+plain.lists+plain.mutations != 0 {
				t.Fatal(name, policy, "missing capability", err, other.ran)
			}
		}
		for _, owners := range []*computerFileOwners{nil, {}} {
			if err := c.call(owners, authority.LegacyProtectedFiles); err == nil {
				t.Fatal(name, "absent producer accepted")
			}
		}
	}
}
