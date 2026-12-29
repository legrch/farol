// Package connector owns the saved connector settings, start, close and resume.
package connector

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
)

// The saved connector settings as the connector rules read them. The desktop
// stays the only writer of config.json: it sends these values and applies the
// returned Delta. Field names are the ones the file stores, and every time is
// canonical text the caller supplies.

// RuntimeState is the last known state of the connector process.
type RuntimeState string

const (
	RuntimeReady       RuntimeState = "ready"
	RuntimeUnreachable RuntimeState = "unreachable"
	RuntimeUnknown     RuntimeState = "outcome_unknown"
)

// Reachability is what the Connect setup step says about the connector.
type Reachability string

const (
	ReachabilityUnknown Reachability = "unknown"
	Reachable           Reachability = "reachable"
	Unreachable         Reachability = "unreachable"
)

// Credential says whether the tunnel runtime key is in the private store.
type Credential string

const (
	CredentialMissing Credential = "missing"
	CredentialStored  Credential = "stored"
)

// ClientSelection names the exact tunnel client executable the owner chose.
type ClientSelection struct {
	ExecutablePath   string `json:"executablePath"`
	ExecutableSHA256 string `json:"executableSha256"`
	Version          string `json:"version"`
	Protocol         string `json:"protocol"`
}

// TunnelClient is a saved client selection.
type TunnelClient struct {
	ClientSelection
	VerifiedAt string `json:"verifiedAt"`
}

// AppSelection is the owner's ChatGPT app choice for one connector generation.
// It routes a check and proves nothing.
type AppSelection struct {
	Name                string `json:"name"`
	TunnelID            string `json:"tunnelId"`
	ConnectorGeneration uint64 `json:"connectorGeneration"`
}

// RuntimeObservation is what one start or probe saw.
type RuntimeObservation struct {
	State              RuntimeState `json:"state"`
	RuntimeGeneration  string       `json:"runtimeGeneration"`
	ComputerGeneration uint64       `json:"computerGeneration"`
	BuildID            string       `json:"buildId"`
}

// Runtime is a saved observation under the connector generation it saw.
type Runtime struct {
	RuntimeObservation
	ConnectorGeneration uint64 `json:"connectorGeneration"`
	ObservedAt          string `json:"observedAt"`
}

// ChallengeRequest is a new one-time challenge for a ready runtime.
type ChallengeRequest struct {
	Challenge          string `json:"challenge"`
	RuntimeGeneration  string `json:"runtimeGeneration"`
	ComputerGeneration uint64 `json:"computerGeneration"`
	BuildID            string `json:"buildId"`
}

// Challenge is a saved, unanswered challenge.
type Challenge struct {
	Value              string `json:"value"`
	ChallengeSHA256    string `json:"challengeSha256"`
	RuntimeGeneration  string `json:"runtimeGeneration"`
	ComputerGeneration uint64 `json:"computerGeneration"`
	BuildID            string `json:"buildId"`
	PreparedAt         string `json:"preparedAt"`
}

// AttachmentProof is the answered challenge. A nil WorkspaceID states that no
// folder is configured.
type AttachmentProof struct {
	WorkspaceID        *string `json:"workspaceId"`
	RuntimeGeneration  string  `json:"runtimeGeneration"`
	ComputerGeneration uint64  `json:"computerGeneration"`
	BuildID            string  `json:"buildId"`
	ChallengeSHA256    string  `json:"challengeSha256"`
	ReceiptSHA256      string  `json:"receiptSha256"`
}

// Attachment is a saved proof under its tunnel and connector generation.
type Attachment struct {
	AttachmentProof
	TunnelID            string `json:"tunnelId"`
	ConnectorGeneration uint64 `json:"connectorGeneration"`
	VerifiedAt          string `json:"verifiedAt"`
}

// Connector is the saved connector record. AppVerificationPending is absent in
// older settings, which is not the same document as false.
type Connector struct {
	Generation             uint64        `json:"generation"`
	Profile                string        `json:"profile"`
	TunnelID               *string       `json:"tunnelId"`
	TunnelClient           *TunnelClient `json:"tunnelClient"`
	Credential             Credential    `json:"credential"`
	ChatGPTApp             *AppSelection `json:"chatgptApp,omitempty"`
	AppVerificationPending *bool         `json:"appVerificationPending,omitempty"`
	Runtime                *Runtime      `json:"runtime"`
	Challenge              *Challenge    `json:"challenge"`
	Attachment             *Attachment   `json:"attachment"`
	LastVerifiedAttachment *Attachment   `json:"lastVerifiedAttachment"`
}

// Verification is one saved setup step verification.
type Verification struct {
	Profile           string  `json:"profile"`
	ConfigRevision    uint64  `json:"configRevision"`
	WorkspaceID       *string `json:"workspaceId"`
	RuntimeGeneration string  `json:"runtimeGeneration"`
	BuildID           string  `json:"buildId"`
	Protocol          string  `json:"protocol"`
	VerifiedAt        string  `json:"verifiedAt"`
}

// Readiness is the Connect setup step.
type Readiness struct {
	Visited        bool          `json:"visited"`
	Skipped        bool          `json:"skipped"`
	Configured     bool          `json:"configured"`
	Reachable      Reachability  `json:"reachable"`
	Verified       *Verification `json:"verified"`
	NeedsAction    *string       `json:"needsAction"`
	Unavailable    *string       `json:"unavailable"`
	OutcomeUnknown bool          `json:"outcomeUnknown"`
	Recovery       string        `json:"recovery,omitempty"`
}

// RootIdentity is the folder the owner approved, by device and inode.
type RootIdentity struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
}

// AccessCheck is what the last folder check saw.
type AccessCheck struct {
	BuildID            string       `json:"buildId"`
	ComputerGeneration uint64       `json:"computerGeneration"`
	VerifiedAt         string       `json:"verifiedAt"`
	RootIdentity       RootIdentity `json:"rootIdentity"`
}

// Workspace is one approved folder. One saved before folder identities existed
// has no RootIdentity and carries no authority. Only the resume rules read the
// identity and the check.
type Workspace struct {
	WorkspaceID  string        `json:"workspaceId"`
	RootIdentity *RootIdentity `json:"rootIdentity,omitempty"`
	AccessCheck  *AccessCheck  `json:"accessCheck,omitempty"`
}

// Computer is what the connector rules read of the Computer settings.
// Verification is the Computer setup step's, not the connector's.
type Computer struct {
	Generation   uint64        `json:"generation"`
	Workspaces   []Workspace   `json:"workspaces"`
	Verification *Verification `json:"verified"`
}

// Settings is one revision of the facts above.
type Settings struct {
	Revision  uint64    `json:"revision"`
	Computer  Computer  `json:"computer"`
	Connector Connector `json:"connector"`
	Connect   Readiness `json:"connect"`
}

// RecordStatus is what became of one change of the connector record.
type RecordStatus uint8

const (
	// RecordDone: the document holds the change.
	RecordDone RecordStatus = iota + 1
	// RecordRefused: provably nothing was written.
	RecordRefused
	// RecordUnknown: the change may be saved. It is never retried.
	RecordUnknown
)

// Recorded answers one change, with the document as it then stands, nil where
// the settings cannot be shown.
type Recorded struct {
	Status   RecordStatus
	Code     string
	Document *document.Object
	// SourceChanged says a credential settlement found another durable document.
	SourceChanged bool
}

// AuthorityVerified is what a verification found beside its answer.
type AuthorityVerified struct {
	Recorded
	WritableByOthers bool
	Drift            folder.Drift
	// Unread: the check did not read its folder in time and judged nothing.
	Unread bool
}
