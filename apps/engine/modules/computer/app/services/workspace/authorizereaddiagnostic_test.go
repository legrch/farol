package workspace

import (
	"reflect"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

type capturedBinding struct {
	*native
	value *clientport.ReadDiagnosticSnapshot
}

// The diagnostic is bound to the caller, the grant and the descriptor of the
// admission.
func TestReadDiagnosticBindsTheAdmission(t *testing.T) {
	s, _, _, n, _, r := fixture(t)
	var value clientport.ReadDiagnosticSnapshot
	r.RelativePath = "note.md"
	s.Files = capturedBinding{n, &value}
	if _, err := diagnostic(s, r); err != nil {
		t.Fatal(err)
	}
	want := clientport.ReadDiagnosticSnapshot{
		WorkspaceID:  "work",
		RelativePath: "note.md",
		AuthorityID:  "grant",
		ComputerID:   "computer",
		Identity: authority.Identity{
			OwnerID:   "owner",
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 4,
		},
		ParticipantID:      "critic",
		ComputerGeneration: 3,
		Mode:               authority.Subtree,
		Descriptor: clientport.Descriptor{
			WorkspaceID: "work",
			Root:        "/work",
			ApprovedRoot: workspace.Root{
				Path:   "/work",
				Device: "1",
				Inode:  "2",
			},
		},
	}
	if !reflect.DeepEqual(value, want) {
		t.Fatalf("bound another admission %#v", value)
	}
}

func TestAuthorizeReadDiagnosticDoesNotReadAndRechecksRevocation(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		s, p, a, n, _, r := fixture(t)
		snapshots := 0
		p.hook = func() {
			snapshots++
			if revoke && snapshots == 2 {
				a.a.Capabilities = nil
			}
		}
		binding, err := diagnostic(s, r)
		if n.reads != 0 || n.lists != 0 || snapshots != 2 {
			t.Fatalf("unexpected native call or admission count: %+v %d", n, snapshots)
		}
		if revoke {
			expectFailure(t, err, "AUTHORITY_CAPABILITY_DENIED", "computer-policy")
		} else if err != nil || len(binding) != 64 {
			t.Fatal(err)
		}
	}
}

// An unbound diagnostic is a refusal with no binding, never an empty success.
func TestAuthorizeReadDiagnosticRefusesWhenBindingFails(t *testing.T) {
	s, _, _, n, _, r := fixture(t)
	s.Files = unbound{n}
	binding, err := diagnostic(s, r)
	if binding != "" {
		t.Fatal("binding disclosed despite failure", binding)
	}
	expectFailure(t, err, "WORKSPACE_HELPER_FAILED", "native-workspace")
}
