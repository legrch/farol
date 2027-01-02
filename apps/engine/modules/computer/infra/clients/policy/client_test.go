package policy

import (
	"context"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
	"github.com/legrch/farol/tests/support/files"
)

// Adapter routing doubles only; native descriptor/CAS evidence is separate.
type fileOwnerDouble struct {
	files.Unasked
	reads      int
	lists      int
	mutations  int
	descriptor clientport.Descriptor
	mutation   clientport.MutationRequest
}

type diagnosticPolicyDouble struct {
	fileOwnerDouble
	calls int
	binds int
	err   error
}

func (d *diagnosticPolicyDouble) AuthorizeReadDiagnostic(context.Context, clientport.ReadRequest) error {
	d.calls++
	return d.err
}

func (d *diagnosticPolicyDouble) BindReadDiagnostic(clientport.ReadRequest, clientport.ReadDiagnosticSnapshot) (string, error) {
	d.binds++
	return "test-binding", d.err
}

func (d *fileOwnerDouble) Read(_ context.Context, r clientport.ReadRequest) (*clientport.ReadResponse, error) {
	d.reads++
	d.descriptor = r.Workspace
	return &clientport.ReadResponse{Text: "synthetic"}, nil
}

func (d *fileOwnerDouble) List(_ context.Context, r clientport.ListRequest) (*clientport.ListResponse, error) {
	d.lists++
	d.descriptor = r.Workspace
	return &clientport.ListResponse{}, nil
}

func (d *fileOwnerDouble) Mutate(_ context.Context, r clientport.MutationRequest) (*mutation.Receipt, error) {
	d.mutations++
	d.mutation = r
	return &mutation.Receipt{}, nil
}

func TestPoliciesUnknownPolicyNeverTouchesAProducer(t *testing.T) {
	d := &fileOwnerDouble{}
	owners := &Client{
		LegacyRead:     d,
		RootRead:       d,
		LegacyMutation: d,
		RootMutation:   d,
	}
	if _, err := owners.Read(context.Background(), clientport.ReadRequest{Workspace: clientport.Descriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown read policy accepted")
	}
	if _, err := owners.List(context.Background(), clientport.ListRequest{Workspace: clientport.Descriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown list policy accepted")
	}
	if _, err := owners.Mutate(context.Background(), clientport.MutationRequest{Workspace: clientport.MutationDescriptor{FilePolicy: "unknown"}}); err == nil {
		t.Fatal("unknown mutation policy accepted")
	}
	if d.reads+d.lists+d.mutations != 0 {
		t.Fatal("unknown policy reached a producer")
	}
	if _, err := New("../invalid"); err == nil {
		t.Fatal("invalid trusted home accepted")
	}
}

// routedOwner records which capability ran.
type routedOwner struct {
	fileOwnerDouble
	ran []string
}

func (d *routedOwner) Inspect(context.Context, clientport.ListRequest) (*clientport.DirectoryBinding, error) {
	d.ran = append(d.ran, "inspect")
	return nil, nil
}

func (d *routedOwner) Search(context.Context, clientport.SearchRequest) (*clientport.SearchResponse, error) {
	d.ran = append(d.ran, "search")
	return nil, nil
}

func (d *routedOwner) AuthorizeReadDiagnostic(context.Context, clientport.ReadRequest) error {
	d.ran = append(d.ran, "authorize")
	return nil
}

func (d *routedOwner) BindReadDiagnostic(clientport.ReadRequest, clientport.ReadDiagnosticSnapshot) (string, error) {
	d.ran = append(d.ran, "bind")
	return "", nil
}

func (d *routedOwner) Mutate(context.Context, clientport.MutationRequest) (*mutation.Receipt, error) {
	d.ran = append(d.ran, "mutate")
	return nil, nil
}

func checkPolicy(t *testing.T, name string, call func(*Client, authority.FilePolicy) error) {
	t.Helper()
	const request = "WORKSPACE_INVALID_REQUEST (file-policy)"
	for _, policy := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		legacy, root := &routedOwner{}, &routedOwner{}
		chosen, other := legacy, root
		if policy == authority.RootScopedFiles {
			chosen, other = root, legacy
		}
		owners := &Client{
			LegacyRead:     legacy,
			RootRead:       root,
			LegacyMutation: legacy,
			RootMutation:   root,
		}
		if err := call(owners, policy); err != nil || len(chosen.ran) != 1 || chosen.ran[0] != name || len(other.ran) != 0 {
			t.Fatal(name, policy, err, chosen.ran, other.ran)
		}
		if err := call(owners, "unknown"); err == nil || err.Error() != request || len(chosen.ran) != 1 || len(other.ran) != 0 {
			t.Fatal(name, "unknown policy", err)
		}
	}
	for _, owners := range []*Client{nil, {}} {
		if err := call(owners, authority.LegacyProtectedFiles); err == nil || err.Error() != request {
			t.Fatal(name, "absent producer accepted")
		}
	}
}
