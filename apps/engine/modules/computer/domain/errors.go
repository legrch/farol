// Package domain names what the rules of Computer refuse, each by its code as its
// text. The entities are in the packages below; none is imported here.
package domain

import (
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// What an engine that offers an unusable set of methods is refused with. None
// of its tools is served then: a part of a set would leave an effect that
// cannot be looked back at.
var (
	ErrMutations = failure.New(failure.Refused, "connector_mutation_capabilities_invalid")
	ErrProcesses = failure.New(failure.Refused, "connector_process_capabilities_invalid")
	ErrTasks     = failure.New(failure.Refused, "TASK_CAPABILITY_UNAVAILABLE")
	// ErrGeneration refuses a launch without a connector generation for an
	// engine that offers changes or commands.
	ErrGeneration = failure.New(failure.Refused, "invalid_connector_generation")
)

// The refusals of a settings document and of a change to it.
var (
	// ErrDocumentSyntax is text that is not one JSON document.
	ErrDocumentSyntax = errors.New("settings document is not JSON")
	// ErrDocumentShape is a document the schema refuses.
	ErrDocumentShape = errors.New("settings document has another shape")
	// ErrPolicyInput is an input that is no change. Nothing was asked for it.
	ErrPolicyInput     = errors.New("SETTINGS_POLICY_REQUEST_INVALID")
	ErrSettingsUnheld  = errors.New("SETTINGS_UNAVAILABLE")
	ErrSettingsNothing = errors.New("settings: nothing was stated")
	// ErrSettingsUnsupported is a document the edit delivery slot cannot be read
	// from: the historical journal is never shown as an empty slot.
	ErrSettingsUnsupported = errors.New("settings document has no delivery slot")
	ErrCodexContradiction  = errors.New("a check of Codex contradicts itself")
)

// The states of the settings file that no write may replace.
var (
	ErrSettingsCorrupt  = errors.New("SETTINGS_CORRUPT")
	ErrSettingsUnsafe   = errors.New("SETTINGS_UNSAFE")
	ErrSettingsRename   = errors.New("CONFIG_RENAME_REQUIRED")
	ErrSettingsTooLarge = errors.New("SETTINGS_TOO_LARGE")
	// ErrSettingsWriteUnknown refuses every later write through a store whose
	// conditional publication may or may not have happened.
	ErrSettingsWriteUnknown = errors.New("SETTINGS_WRITE_OUTCOME_UNKNOWN")
)

// The refusals of opening the profile of a launch.
var (
	ErrProfileComputer = errors.New("SETTINGS_COMPUTER_MISMATCH")
	ErrProfileSettings = errors.New("SETTINGS_READ_FAILED")
	// ErrProfileBinding is a launch that no profile can be bound for,
	// ErrProfileStorage a state directory that holds no usable one.
	ErrProfileBinding = errors.New("PROFILE_BINDING_INVALID")
	ErrProfileStorage = errors.New("native_profile_storage_invalid")
)

// ErrPublicationUnknown is a publication whose effect may have happened.
var ErrPublicationUnknown = errors.New("COMPUTER_PUBLICATION_UNKNOWN")

// The refusals of the fence that keeps work apart from a phase that only reads.
var (
	ErrFenceRoot    = failure.New(failure.Refused, "EXECUTION_FENCE_ROOT_NOT_ABSOLUTE")
	ErrFenceUnsafe  = failure.New(failure.Refused, "COMPUTER_EXECUTION_FENCE_ROOT_UNSAFE")
	ErrFenceLock    = failure.New(failure.Refused, "EXECUTION_FENCE_LOCK_UNSAFE")
	ErrFenceSupport = failure.New(failure.Refused, "EXECUTION_FENCE_LOCK_UNSUPPORTED")
	ErrFenceBusy    = failure.New(failure.Refused, "EXECUTION_FENCE_ACTIVE_COMPUTER_WORK")
	ErrFenceHeld    = failure.New(failure.Refused, "EXECUTION_FENCE_MUTATION_HELD")
	ErrFenceShell   = failure.New(failure.Refused, "EXECUTION_FENCE_UNVERIFIED_SHELL")
	ErrFenceRecord  = failure.New(failure.Refused, "EXECUTION_FENCE_RECORD_INVALID")
	ErrFenceActive  = failure.New(failure.Refused, "COMPUTER_SUMMARY_PHASE_ACTIVE")
	ErrFenceUnread  = failure.New(failure.Refused, "COMPUTER_EXECUTION_FENCE_UNREADABLE")
	// ErrFenceRelease: an admission could not be given up, whether its effect ran or
	// was refused.
	ErrFenceRelease = failure.New(failure.Unknown, "COMPUTER_EXECUTION_FENCE_RELEASE_FAILED")
)

// The refusals of the lifetime shared by the members of one launch.
var (
	ErrLifecycleRoot     = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_ROOT_INVALID")
	ErrLifecycleUnsafe   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_ROOT_UNSAFE")
	ErrLifecycleSupport  = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_UNSUPPORTED")
	ErrLifecycleLock     = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_LOCK_UNSAFE")
	ErrLifecycleMember   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_UNVERIFIED")
	ErrLifecycleMarker   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_MARKER_UNSAFE")
	ErrLifecycleDigest   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_DIGEST_INVALID")
	ErrLifecycleReused   = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_DIGEST_REUSED")
	ErrLifecyclePrepared = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_UNPREPARED")
	ErrLifecycleRevoked  = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_REVOKED")
	ErrLifecycleStop     = failure.New(failure.Refused, "COMPUTER_MCP_LIFECYCLE_STOP_UNVERIFIED")
	ErrLifecycleStopped  = failure.New(failure.Refused, "COMPUTER_MCP_PREPARATION_STOPPED")
	ErrLifecyclePending  = failure.New(failure.Refused, "COMPUTER_MCP_RECONCILIATION_PENDING")
	ErrLifecycleShell    = failure.New(failure.Refused, "COMPUTER_MCP_SHELL_CLEANUP_UNVERIFIED")
	// What one connection of a member is refused: a call before it joined or
	// after it left, a second join, and a departure under its own calls.
	ErrLifecycleUnjoined = failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_UNJOINED")
	ErrLifecycleJoined   = failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_JOINED")
	ErrLifecycleBusy     = failure.New(failure.Refused, "COMPUTER_MCP_MEMBER_BUSY")
	// A call that a standing Stop refuses, and one that a Stop overtook: the
	// second may have done its work.
	ErrLifecycleStopping  = failure.New(failure.Refused, "COMPUTER_MCP_STOPPING")
	ErrLifecycleOvertaken = failure.New(failure.Unknown, "COMPUTER_MCP_STOPPING")
	// ErrLifecycleAbsent: this core has no launch root to admit a member to.
	ErrLifecycleAbsent = failure.New(failure.Unavailable, "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE")
)

// The refusals of a stop that the journal records.
var (
	ErrStopRefused  = errors.New("COMPUTER_STOP_PREREQUISITE_REFUSED")
	ErrStopPending  = errors.New("COMPUTER_STOP_PREREQUISITE_PENDING")
	ErrStopCapacity = errors.New("COMPUTER_STOP_PREREQUISITE_CAPACITY")
	ErrStopUnknown  = errors.New("COMPUTER_STOP_PREREQUISITE_UNKNOWN")
)
