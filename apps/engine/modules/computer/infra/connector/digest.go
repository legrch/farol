package connector

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	domain "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// Digest makes the digests of the connector's evidence and of a published
// approval. The desktop and a stored journal compare them across versions, so the records below are frozen
// here, apart from the generated wire: the same members, in the same order.
type Digest struct{}

var (
	_ capability.ConnectorDigester = Digest{}
	_ capability.CloseDigester     = Digest{}
	_ client.PublicationCodec      = Digest{}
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

// ApprovalDigest digests one published approval.
func (Digest) ApprovalDigest(a authority.Approval) (string, error) {
	return digested(a)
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
