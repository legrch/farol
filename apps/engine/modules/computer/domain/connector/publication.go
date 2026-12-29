package connector

import (
	"encoding/hex"
	"errors"
	"slices"
	"strconv"

	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
)

// The connector and its checks share the same wire identities and receipts.
type (
	Binding             = wire.Binding
	Execution           = wire.Execution
	Publication         = wire.Publication
	VerificationReceipt = wire.VerificationReceipt
	CatalogueReceipt    = wire.CatalogueReceipt
	VerificationState   = wire.VerificationState
)

// ValidID reports an identifier of the wire.
func ValidID(value string) bool { return wire.ValidID(value) }

// ValidDecimal reports the canonical decimal of a 64-bit number.
func ValidDecimal(value string) bool { return wire.ValidDecimal(value) }

// Endpoint is the exact socket a connector listens on and the token that
// admits it, under its binding.
type Endpoint struct {
	Binding    Binding
	SocketPath string
	Token      string
}

// CodexRoot is a Computer-owned copy of the path identity of a selected root.
type CodexRoot struct {
	Path               string
	Device             string
	Inode              string
	GitCommonDirectory string
}

// CodexBinding is a Computer-owned copy of the selected provider binding.
type CodexBinding struct {
	Provider     string
	ProfileID    string
	HostID       string
	ProjectID    string
	WorkspaceID  string
	Project      CodexRoot
	Writer       CodexRoot
	ModelAlias   string
	Model        string
	Effort       string
	ConfigDigest string
}

// CodexRead is a Computer-owned copy of the selected provider thread read
// an Open reports. Computer never holds a Task value for it.
type CodexRead struct {
	Binding  CodexBinding
	ThreadID string
	TurnID   string
}

// Opened is everything one successful Open reports about its slot. The
// optional pointers are absent until the owner that sets them has run.
type Opened struct {
	Endpoint             Endpoint
	Execution            Execution
	AdmissionOperationID string
	CodexRead            *CodexRead
	LaunchFile           *string
	LaunchSHA256         *string
}

// Host is an immutable exact host lifetime selected by trusted root. None of
// these values or the execution IDs may come from an MCP request body.
type Host struct {
	ProfileID, BackendGeneration, BuildID, RuntimeID, LaunchDigest string
	ConnectorGeneration                                            uint64
}

// Unconfirmed marks a failure that follows an acknowledged or possibly
// committed participant publication as unknown, whatever class its cause
// has. The cause stays reachable; cause may be nil.
func Unconfirmed(cause error) error {
	return errors.Join(authority.Fail("COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN", "connector-owner"), cause)
}

// AfterPublication classifies a failure of an Open step that runs after
// Publish or Resume returned nil, while the participant is written and the
// Open has not yet settled. Such a failure is never a refusal: it is unknown
// with the publication code and its cause stays reachable. An error that
// already says unknown passes through, and nil stays nil.
func AfterPublication(err error) error {
	if err == nil || kernel.Marked(err) {
		return err
	}
	return Unconfirmed(err)
}

// ExecutionCeiling is an independent copy of the original verified
// publication seal. Exporting it does not grant liveness. Trusted root maps it to
// execution's constructor DTO once and retains that issuer with this exact owner.
// Subsequent operations and final disclosure still pass peer.CurrentTaskAdmission.
type ExecutionCeiling struct {
	Participant authority.Participant
	Approval    authority.Approval
}

// ParseGeneration reads the Settings connector generation an Open names:
// exact decimal text of a positive 64-bit value.
func ParseGeneration(text string) (uint64, bool) {
	generation, err := strconv.ParseUint(text, 10, 64)
	return generation, err == nil && generation != 0
}

// PublicationFence is the activation fence a publication was acknowledged
// under, exactly as strconv reads it: text that is not decimal reads as zero
// and an overflowing value as the largest one.
func PublicationFence(p Publication) uint64 {
	fence, _ := strconv.ParseUint(p.Fence, 10, 64)
	return fence
}

// ParseChallenge reads the verification challenge digest an Open names: the
// hex text of exactly 32 bytes.
func ParseChallenge(text string) ([32]byte, bool) {
	var challenge [32]byte
	value, err := hex.DecodeString(text)
	if err != nil || len(value) != len(challenge) {
		return challenge, false
	}
	copy(challenge[:], value)
	return challenge, true
}

// LaunchPolicy derives the policy one connector participant is admitted
// with from the current approval. Every approved workspace is a subtree; it
// keeps its approved access only when write is composed (the shared mutation
// owner), and is read-only otherwise. List, read, search and verify are kept;
// write needs write; shell and the approved commands need shell, which is
// composed only together with write. The connector never gets network. A
// policy with write gives the participant task mutation ownership.
func LaunchPolicy(approval authority.Approval, write, shell bool) (authority.Policy, authority.Ownership) {
	policy := authority.Policy{FilePolicy: approval.FilePolicy, ExcludedPaths: approval.Clone().ExcludedPaths, Network: authority.NoNetwork,
		Commands: authority.NoCommands, ExpiresAt: approval.ExpiresAt}
	if shell {
		policy.Commands = approval.Commands
	}
	for _, workspace := range approval.Workspaces {
		access := authority.ReadAccess
		if write {
			access = workspace.Access
		}
		policy.Workspaces = append(policy.Workspaces, authority.Scope{WorkspaceID: workspace.WorkspaceID, Root: workspace.Root, Mode: authority.Subtree, Access: access})
	}
	for _, capability := range approval.Capabilities {
		if capability == authority.List || capability == authority.Read || capability == authority.Search || capability == authority.Verify ||
			capability == authority.Write && write || capability == authority.Shell && shell {
			policy.Capabilities = append(policy.Capabilities, capability)
		}
	}
	ownership := authority.NoOwnership
	if slices.Contains(policy.Capabilities, authority.Write) {
		// Existing Computer write-ownership policy, not Task/Chat membership.
		ownership = authority.TaskOwnership
	}
	return policy, ownership
}
