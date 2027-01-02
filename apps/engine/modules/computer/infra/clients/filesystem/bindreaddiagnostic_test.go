package filesystem

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
)

func TestReadDiagnosticBindingInputBytes(t *testing.T) {
	const want = `{"WorkspaceID":"work","RelativePath":"a\u003cb\u003e\u0026c\u2028ж","AuthorityID":"grant","ComputerID":"computer","Identity":{"OwnerID":"owner","SessionID":"session","TaskID":"task","TaskEpoch":4},"ParticipantID":"critic","ComputerGeneration":3,"Mode":"subtree","Descriptor":{"FilePolicy":"","WorkspaceID":"work","Root":"/work","ApprovedRoot":{"Path":"/work","Device":"1","Inode":"2"},"DeniedPaths":null,"ExactFilePaths":null}}`
	value := clientport.ReadDiagnosticSnapshot{
		WorkspaceID:  "work",
		RelativePath: "a<b>&c\u2028ж",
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
	binds := func(value clientport.ReadDiagnosticSnapshot, want string) {
		t.Helper()
		sum := sha256.Sum256([]byte(want))
		if got, err := (&Client{}).BindReadDiagnostic(clientport.BindReadDiagnosticParams{
			Request:  clientport.ReadParams{},
			Snapshot: value,
		}); err != nil || got != hex.EncodeToString(sum[:]) {
			t.Fatalf("binding %s %v is not the digest of %s", got, err, want)
		}
	}
	binds(value, want)
	// Every field has its own value, so a dropped or exchanged one shows.
	binds(clientport.ReadDiagnosticSnapshot{
		WorkspaceID:  "1",
		RelativePath: "2",
		AuthorityID:  "3",
		ComputerID:   "4",
		Identity: authority.Identity{
			OwnerID:   "5",
			SessionID: "6",
			TaskID:    "7",
			TaskEpoch: 8,
		},
		ParticipantID:      "9",
		ComputerGeneration: 10,
		Mode:               "11",
		Descriptor: clientport.Descriptor{
			FilePolicy:  "12",
			WorkspaceID: "13",
			Root:        "14",
			ApprovedRoot: workspace.Root{
				Path:   "15",
				Device: "16",
				Inode:  "17",
			},
			DeniedPaths:    []string{"18"},
			ExactFilePaths: []string{},
		},
	},
		`{"WorkspaceID":"1","RelativePath":"2","AuthorityID":"3","ComputerID":"4","Identity":{"OwnerID":"5","SessionID":"6","TaskID":"7","TaskEpoch":8},"ParticipantID":"9","ComputerGeneration":10,"Mode":"11","Descriptor":{"FilePolicy":"12","WorkspaceID":"13","Root":"14","ApprovedRoot":{"Path":"15","Device":"16","Inode":"17"},"DeniedPaths":["18"],"ExactFilePaths":[]}}`)
	// No field is left out for being empty.
	binds(clientport.ReadDiagnosticSnapshot{}, `{"WorkspaceID":"","RelativePath":"","AuthorityID":"","ComputerID":"","Identity":{"OwnerID":"","SessionID":"","TaskID":"","TaskEpoch":0},"ParticipantID":"","ComputerGeneration":0,"Mode":"","Descriptor":{"FilePolicy":"","WorkspaceID":"","Root":"","ApprovedRoot":{"Path":"","Device":"","Inode":""},"DeniedPaths":null,"ExactFilePaths":null}}`)
}
