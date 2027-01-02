package filesystem

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The authority snapshot as a diagnostic binding covers it, an unset path list
// apart from an empty one.
type diagnosticRecord struct {
	WorkspaceID        string           `json:"WorkspaceID"`
	RelativePath       string           `json:"RelativePath"`
	AuthorityID        string           `json:"AuthorityID"`
	ComputerID         string           `json:"ComputerID"`
	Identity           identityRecord   `json:"Identity"`
	ParticipantID      string           `json:"ParticipantID"`
	ComputerGeneration uint64           `json:"ComputerGeneration"`
	Mode               authority.Mode   `json:"Mode"`
	Descriptor         descriptorRecord `json:"Descriptor"`
}

type identityRecord struct {
	OwnerID   string `json:"OwnerID"`
	SessionID string `json:"SessionID"`
	TaskID    string `json:"TaskID"`
	TaskEpoch uint64 `json:"TaskEpoch"`
}

type descriptorRecord struct {
	FilePolicy     authority.FilePolicy `json:"FilePolicy"`
	WorkspaceID    string               `json:"WorkspaceID"`
	Root           string               `json:"Root"`
	ApprovedRoot   approvedRootRecord   `json:"ApprovedRoot"`
	DeniedPaths    []string             `json:"DeniedPaths"`
	ExactFilePaths []string             `json:"ExactFilePaths"`
}

type approvedRootRecord struct {
	Path   string `json:"Path"`
	Device string `json:"Device"`
	Inode  string `json:"Inode"`
}

// BindReadDiagnostic hashes only the application-owned authority snapshot; it
// does not access the workspace or establish any authority.
func (w *Client) BindReadDiagnostic(params clientport.BindReadDiagnosticParams) (string, error) {
	v := params.Snapshot

	i, d := v.Identity, v.Descriptor
	raw, err := json.Marshal(diagnosticRecord{
		WorkspaceID:  v.WorkspaceID,
		RelativePath: v.RelativePath,
		AuthorityID:  v.AuthorityID,
		ComputerID:   v.ComputerID,
		Identity: identityRecord{
			OwnerID:   i.OwnerID,
			SessionID: i.SessionID,
			TaskID:    i.TaskID,
			TaskEpoch: i.TaskEpoch,
		},
		ParticipantID:      v.ParticipantID,
		ComputerGeneration: v.ComputerGeneration,
		Mode:               v.Mode,
		Descriptor: descriptorRecord{
			FilePolicy:  d.FilePolicy,
			WorkspaceID: d.WorkspaceID,
			Root:        d.Root,
			ApprovedRoot: approvedRootRecord{
				Path:   d.ApprovedRoot.Path,
				Device: d.ApprovedRoot.Device,
				Inode:  d.ApprovedRoot.Inode,
			},
			DeniedPaths:    d.DeniedPaths,
			ExactFilePaths: d.ExactFilePaths,
		},
	})
	if err != nil {
		return "", err
	}
	return digest.Of(raw), nil
}
