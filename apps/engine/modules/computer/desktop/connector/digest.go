package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Digest makes the digests of the host edge, each the hexadecimal SHA-256 of
// a value's JSON encoding: the publication receipt's approval digest and the
// connection check's scope digest.
type Digest struct{}

// ApprovalDigest digests one published approval.
func (Digest) ApprovalDigest(a authority.Approval) (string, error) {
	digest, err := json.Marshal(a)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(digest)
	return hex.EncodeToString(h[:]), nil
}

// The scope digest's input. The request keeps its own tags; the selection and
// the binding are written as the stored digests expect them.
type checkScopeRecord struct {
	Request  domain.Request       `json:"request"`
	Selected checkSelectionRecord `json:"selected"`
	Native   checkBindingRecord   `json:"native"`
}
type checkSelectionRecord struct {
	Mode               domain.Mode `json:"mode"`
	AppName            string      `json:"appName"`
	Model              string      `json:"model"`
	TunnelID           string      `json:"tunnelId"`
	WorkspaceID        string      `json:"workspaceId"`
	Challenge          string      `json:"challenge"`
	ChallengeDigest    string      `json:"challengeDigest"`
	AttachmentDigest   string      `json:"attachmentDigest"`
	ComputerGeneration string      `json:"computerGeneration"`
	DocumentDigest     string      `json:"documentDigest"`
}
type checkBindingRecord struct {
	BuildID             string `json:"BuildID"`
	BackendGeneration   string `json:"BackendGeneration"`
	RuntimeID           string `json:"RuntimeID"`
	ConnectorGeneration string `json:"ConnectorGeneration"`
	ComputerGeneration  string `json:"ComputerGeneration"`
	ChallengeDigest     string `json:"ChallengeDigest"`
	ProofDigest         string `json:"ProofDigest"`
	ProofWorkspaceID    string `json:"ProofWorkspaceID"`
	ProofCurrent        bool   `json:"ProofCurrent"`
}

// ScopeDigest digests one connection check's original scope.
func (Digest) ScopeDigest(in client.ConnectionCheckScopeInput) (string, error) {
	s, n := in.Selected, in.Native
	raw, err := json.Marshal(checkScopeRecord{
		Request: in.Request,
		Selected: checkSelectionRecord{Mode: s.Mode, AppName: s.AppName, Model: s.Model, TunnelID: s.TunnelID, WorkspaceID: s.WorkspaceID,
			Challenge: s.Challenge, ChallengeDigest: s.ChallengeDigest, AttachmentDigest: s.AttachmentDigest,
			ComputerGeneration: s.ComputerGeneration, DocumentDigest: s.DocumentDigest},
		Native: checkBindingRecord{BuildID: n.BuildID, BackendGeneration: n.BackendGeneration, RuntimeID: n.RuntimeID,
			ConnectorGeneration: n.ConnectorGeneration, ComputerGeneration: n.ComputerGeneration, ChallengeDigest: n.ChallengeDigest,
			ProofDigest: n.ProofDigest, ProofWorkspaceID: n.ProofWorkspaceID, ProofCurrent: n.ProofCurrent},
	})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
