package connector

import (
	"errors"
	"slices"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	kernel "github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

// Endpoint is the exact socket a connector listens on and the token that
// admits it, under its binding.
type Endpoint struct {
	Binding    identity.Binding
	SocketPath string
	Token      string
}

// Opened is everything one successful Open reports about its slot. The
// optional pointers are absent until the owner that sets them has run.
type Opened struct {
	Endpoint             Endpoint
	Execution            identity.Execution
	AdmissionOperationID string
	Commands             authority.Commands
	ShellRefusal         *string
	LaunchFile           *string
	LaunchSHA256         *string
}

// Host is an immutable exact host lifetime selected by trusted root. None of
// these values or the execution IDs may come from an MCP request body.
type Host struct {
	Client              identity.Client
	ProfileID           string
	BackendGeneration   string
	BuildID             string
	RuntimeID           string
	LaunchDigest        string
	ConnectorGeneration uint64
}

// ConnectionID scopes commands to the configured connection. Settings rotates
// the connector generation on replacement. Neither the runtime nor any key,
// launch digest or tunnel credential participates in the identity.
func (h Host) ConnectionID() string {
	if !h.Client.Valid() || h.ProfileID == "" || h.ConnectorGeneration == 0 {
		return ""
	}
	prefix := "connection\x00"
	if h.Client != identity.ChatGPT {
		prefix += string(h.Client) + "\x00"
	}
	return digest.Of([]byte(prefix + h.ProfileID + "\x00" + strconv.FormatUint(h.ConnectorGeneration, 10)))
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
func PublicationFence(p identity.Publication) uint64 {
	fence, _ := strconv.ParseUint(p.Fence, 10, 64)
	return fence
}

// LaunchPolicy derives the policy one connector participant is admitted
// with from the current approval. Every approved workspace is a subtree; it
// keeps its approved access only when write is composed (the shared mutation
// owner), and is read-only otherwise. List, read, search and verify are kept;
// write needs the shared writer. Restricted commands need the qualified shell.
// Full commands need the writer and inherit the approved network. A
// policy with write or full shell gives the participant task mutation ownership.
func LaunchPolicy(approval authority.Approval, write, shell bool) (authority.Policy, authority.Ownership) {
	policy := authority.Policy{
		FilePolicy:    approval.FilePolicy,
		ExcludedPaths: approval.Clone().ExcludedPaths,
		Network:       authority.NoNetwork,
		Commands:      authority.NoCommands,
		ExpiresAt:     approval.ExpiresAt,
	}
	// Full has its own native producer, even when restricted support is withheld.
	if approval.Commands == authority.FullCommands {
		shell = write
	}
	if shell {
		policy.Commands = approval.Commands
		policy.Network = policy.Commands.Network()
	}
	for _, workspace := range approval.Workspaces {
		access := authority.ReadAccess
		if write {
			access = workspace.Access
		}
		policy.Workspaces = append(policy.Workspaces, authority.Scope{
			WorkspaceID: workspace.WorkspaceID,
			Root:        workspace.Root,
			Mode:        authority.Subtree,
			Access:      access,
		})
	}
	for _, capability := range approval.Capabilities {
		if capability == authority.List || capability == authority.Read || capability == authority.Search || capability == authority.Verify ||
			capability == authority.Write && write || capability == authority.Shell && shell {
			policy.Capabilities = append(policy.Capabilities, capability)
		}
	}
	ownership := authority.NoOwnership
	if slices.Contains(policy.Capabilities, authority.Write) || policy.Commands == authority.FullCommands {
		// Existing Computer write-ownership policy, not Task/Chat membership.
		ownership = authority.TaskOwnership
	}
	return policy, ownership
}
