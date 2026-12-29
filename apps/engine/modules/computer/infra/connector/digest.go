package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/check"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Digest makes the digests of the connector's evidence, of a published approval
// and of a connection check's scope. The desktop and a
// stored journal compare them across versions, so the records below are frozen
// here, apart from the generated wire: the same members, in the same order.
type Digest struct{}

var (
	_ capability.ConnectorDigester   = Digest{}
	_ capability.CloseDigester       = Digest{}
	_ client.PublicationCodec        = Digest{}
	_ client.ConnectionCheckDigester = Digest{}
)

type bindingRecord struct {
	BuildID             string `json:"buildId"`
	ProfileID           string `json:"profileId"`
	BackendGeneration   string `json:"backendGeneration"`
	RuntimeID           string `json:"runtimeId"`
	ConnectorGeneration string `json:"connectorGeneration"`
}

type executionRecord struct {
	OwnerID       string `json:"ownerId"`
	SessionID     string `json:"sessionId"`
	TaskID        string `json:"taskId"`
	TaskEpoch     string `json:"taskEpoch"`
	ParticipantID string `json:"participantId"`
	TurnID        string `json:"turnId"`
	Generation    string `json:"generation"`
}

type receiptRecord struct {
	Binding         bindingRecord   `json:"binding"`
	Execution       executionRecord `json:"execution"`
	ChallengeSHA256 string          `json:"challengeSha256"`
	WorkspaceID     string          `json:"workspaceId"`
	CallIDSHA256    string          `json:"callIdSha256"`
	EntryCount      uint32          `json:"entryCount"`
	Truncated       bool            `json:"truncated"`
}

type catalogueReceiptRecord struct {
	Binding         bindingRecord   `json:"binding"`
	Execution       executionRecord `json:"execution"`
	ChallengeSHA256 string          `json:"challengeSha256"`
	CallIDSHA256    string          `json:"callIdSha256"`
	WorkspaceCount  uint32          `json:"workspaceCount"`
}

type closeRecord struct {
	Recovery string        `json:"recovery,omitempty"`
	Binding  bindingRecord `json:"binding"`
	Closed   bool          `json:"closed"`
}

// CloseDigest digests the receipt of one close: a receipt is of a close that
// was made.
func (Digest) CloseDigest(r domain.CloseReceipt) (string, error) { return digested(closeOf(r)) }

func closeOf(r domain.CloseReceipt) closeRecord {
	return closeRecord{Recovery: r.Recovery, Binding: bindingRecord(r.Binding), Closed: true}
}

// ReceiptDigest digests one workspace receipt.
func (Digest) ReceiptDigest(r wire.VerificationReceipt) (string, error) {
	return digested(receiptOf(r))
}

func receiptOf(r wire.VerificationReceipt) receiptRecord {
	return receiptRecord{Binding: bindingRecord(r.Binding), Execution: executionRecord(r.Execution), ChallengeSHA256: r.ChallengeSHA256,
		WorkspaceID: r.WorkspaceID, CallIDSHA256: r.CallIDSHA256, EntryCount: r.EntryCount, Truncated: r.Truncated}
}

// CatalogueReceiptDigest digests one catalogue receipt.
func (Digest) CatalogueReceiptDigest(r wire.CatalogueReceipt) (string, error) {
	return digested(catalogueReceiptOf(r))
}

func catalogueReceiptOf(r wire.CatalogueReceipt) catalogueReceiptRecord {
	return catalogueReceiptRecord{Binding: bindingRecord(r.Binding), Execution: executionRecord(r.Execution), ChallengeSHA256: r.ChallengeSHA256,
		CallIDSHA256: r.CallIDSHA256, WorkspaceCount: r.WorkspaceCount}
}

// The proof as its digest covers it: every field of the observation, the
// challenge digest as a list of numbers.
type proofRecord struct {
	Host            proofHostRecord    `json:"Host"`
	Binding         proofBindingRecord `json:"Binding"`
	ChallengeDigest [32]byte           `json:"ChallengeDigest"`
	WorkspaceID     string             `json:"WorkspaceID"`
	CallID          string             `json:"CallID"`
	EntryCount      uint32             `json:"EntryCount"`
	Truncated       bool               `json:"Truncated"`
	Catalogue       bool               `json:"Catalogue"`
}
type proofHostRecord struct {
	ProfileID           string `json:"ProfileID"`
	BackendGeneration   string `json:"BackendGeneration"`
	BuildID             string `json:"BuildID"`
	RuntimeID           string `json:"RuntimeID"`
	LaunchDigest        string `json:"LaunchDigest"`
	ConnectorGeneration uint64 `json:"ConnectorGeneration"`
}
type proofBindingRecord struct {
	OwnerID       string `json:"OwnerID"`
	SessionID     string `json:"SessionID"`
	TaskID        string `json:"TaskID"`
	TaskEpoch     uint64 `json:"TaskEpoch"`
	ParticipantID string `json:"ParticipantID"`
	TurnID        string `json:"TurnID"`
}

// ProofDigest digests one proof.
func (Digest) ProofDigest(proof domain.ConnectorVerification) (string, error) {
	h, b := proof.Host, proof.Binding
	return digested(proofRecord{
		Host: proofHostRecord{ProfileID: h.ProfileID, BackendGeneration: h.BackendGeneration, BuildID: h.BuildID,
			RuntimeID: h.RuntimeID, LaunchDigest: h.LaunchDigest, ConnectorGeneration: h.ConnectorGeneration},
		Binding: proofBindingRecord{OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch,
			ParticipantID: b.ParticipantID, TurnID: b.TurnID},
		ChallengeDigest: proof.ChallengeDigest, WorkspaceID: proof.WorkspaceID, CallID: proof.CallID,
		EntryCount: proof.EntryCount, Truncated: proof.Truncated, Catalogue: proof.Catalogue,
	})
}

// ApprovalDigest digests one published approval.
func (Digest) ApprovalDigest(a authority.Approval) (string, error) {
	return digested(a)
}

// The scope digest's input. The request keeps its own tags; the selection and
// the binding are written as the stored digests expect them.
type checkScopeRecord struct {
	Request  domain.Request       `json:"request"`
	Selected checkSelectionRecord `json:"selected"`
	Native   checkBindingRecord   `json:"native"`
}
type checkSelectionRecord struct {
	Mode               check.Mode `json:"mode"`
	AppName            string     `json:"appName"`
	Model              string     `json:"model"`
	TunnelID           string     `json:"tunnelId"`
	WorkspaceID        string     `json:"workspaceId"`
	Challenge          string     `json:"challenge"`
	ChallengeDigest    string     `json:"challengeDigest"`
	AttachmentDigest   string     `json:"attachmentDigest"`
	ComputerGeneration string     `json:"computerGeneration"`
	DocumentDigest     string     `json:"documentDigest"`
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
	return digested(checkScopeRecord{
		Request: in.Request,
		Selected: checkSelectionRecord{Mode: s.Mode, AppName: s.AppName, Model: s.Model, TunnelID: s.TunnelID, WorkspaceID: s.WorkspaceID,
			Challenge: s.Challenge, ChallengeDigest: s.ChallengeDigest, AttachmentDigest: s.AttachmentDigest,
			ComputerGeneration: s.ComputerGeneration, DocumentDigest: s.DocumentDigest},
		Native: checkBindingRecord{BuildID: n.BuildID, BackendGeneration: n.BackendGeneration, RuntimeID: n.RuntimeID,
			ConnectorGeneration: n.ConnectorGeneration, ComputerGeneration: n.ComputerGeneration, ChallengeDigest: n.ChallengeDigest,
			ProofDigest: n.ProofDigest, ProofWorkspaceID: n.ProofWorkspaceID, ProofCurrent: n.ProofCurrent},
	})
}

// digested is the hexadecimal SHA-256 of a record's JSON.
func digested(record any) (string, error) {
	raw, err := json.Marshal(record)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}
