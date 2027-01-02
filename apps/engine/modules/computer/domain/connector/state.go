// Package connector owns the saved connector settings, start, close and resume.
package connector

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/snapshot"
)

// RuntimeState is the last known state of the connector process.
type RuntimeState string

const (
	RuntimeReady       RuntimeState = "ready"
	RuntimeUnreachable RuntimeState = "unreachable"
	RuntimeUnknown     RuntimeState = "outcome_unknown"
)

// Credential says whether the tunnel runtime key is in the private store.
type Credential string

const (
	CredentialMissing Credential = "missing"
	CredentialStored  Credential = "stored"
)

// ClientSelection names the exact tunnel client executable the owner chose.
type ClientSelection struct {
	ExecutablePath   string
	ExecutableSHA256 string
	Version          string
	Protocol         string
}

// TunnelClient is a saved client selection.
type TunnelClient struct {
	ClientSelection
	VerifiedAt string
}

// AppSelection is the owner's ChatGPT app choice for one connector generation.
// It routes a check and proves nothing.
type AppSelection struct {
	Name                string
	TunnelID            string
	ConnectorGeneration uint64
}

// RuntimeObservation is what one start or probe saw.
type RuntimeObservation struct {
	State              RuntimeState
	RuntimeGeneration  string
	ComputerGeneration uint64
	BuildID            string
}

// Runtime is a saved observation under the connector generation it saw.
type Runtime struct {
	RuntimeObservation
	ConnectorGeneration uint64
	ObservedAt          string
}

// Connector is the saved connector record. Confirmation is nil unless ChatGPT
// called Farol over this tunnel with this key.
type Connector struct {
	Generation   uint64
	Profile      string
	TunnelID     *string
	TunnelClient *TunnelClient
	Credential   Credential
	ChatGPTApp   *AppSelection
	Runtime      *Runtime
	Confirmation *Confirmation
}

// Readiness is the Connect setup step.
type Readiness struct {
	Visited        bool
	Skipped        bool
	Configured     bool
	Reachable      snapshot.Reachability
	NeedsAction    *string
	Unavailable    *string
	OutcomeUnknown bool
	Recovery       string
}

// RootIdentity is the folder the owner approved, by device and inode.
type RootIdentity struct {
	Device string
	Inode  string
}

// AccessCheck is what the last folder check saw.
type AccessCheck struct {
	BuildID            string
	ComputerGeneration uint64
	VerifiedAt         string
	RootIdentity       RootIdentity
}

// Workspace is one approved folder. One saved before folder identities existed
// has no RootIdentity and carries no authority. Only the resume rules read the
// identity and the check.
type Workspace struct {
	WorkspaceID  string
	RootIdentity *RootIdentity
	AccessCheck  *AccessCheck
}

// Computer is what the connector rules read of the Computer settings.
// Verification is the Computer setup step's, not the connector's.
type Computer struct {
	Generation   uint64
	Workspaces   []Workspace
	Verification *snapshot.Verification
}

// Settings is one revision of the facts the connector rules read. The settings
// writer applies the returned Delta. Times are canonical text from the caller.
type Settings struct {
	Revision  uint64
	Computer  Computer
	Connector Connector
	Connect   Readiness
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

// Outcome is the answer to one command. Code is empty where it succeeded.
type Outcome struct {
	Status RecordStatus
	Code   string
}

// Succeeded answers a command that did what was asked.
func Succeeded() Outcome {
	return Outcome{Status: RecordDone}
}

// Declined answers a command that provably wrote and sent nothing.
func Declined(code string) Outcome {
	return Outcome{
		Status: RecordRefused,
		Code:   code,
	}
}

// Uncertain answers a command whose effect is not known.
func Uncertain(code string) Outcome {
	return Outcome{
		Status: RecordUnknown,
		Code:   code,
	}
}

// Outcome is the writer's own answer as a command's.
func (r Recorded) Outcome() Outcome {
	return Outcome{
		Status: r.Status,
		Code:   r.Code,
	}
}

// AuthorityVerified is what a verification found beside its answer.
type AuthorityVerified struct {
	Recorded
	Binding          *folder.Binding
	WritableByOthers bool
	Drift            folder.Drift
	// Unread: the check did not read its folder in time and judged nothing.
	Unread bool
}
