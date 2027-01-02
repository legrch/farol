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
	// ErrLifecycleAbsent: the launch root cannot be used, and nothing changed.
	ErrLifecycleAbsent = failure.New(failure.Unavailable, "COMPUTER_MCP_LIFECYCLE_UNAVAILABLE")
)

// The refusals of a stop that the journal records.
var (
	ErrStopRefused  = errors.New("COMPUTER_STOP_PREREQUISITE_REFUSED")
	ErrStopPending  = errors.New("COMPUTER_STOP_PREREQUISITE_PENDING")
	ErrStopCapacity = errors.New("COMPUTER_STOP_PREREQUISITE_CAPACITY")
	ErrStopUnknown  = errors.New("COMPUTER_STOP_PREREQUISITE_UNKNOWN")
)

// ConnectorRefusal is a refusal of a connector rule; its text is the code itself.
type ConnectorRefusal string

func (c ConnectorRefusal) Error() string {
	return string(c)
}

const (
	// ErrConnectorInput: the value does not fit the saved connector any more.
	ErrConnectorInput ConnectorRefusal = "SETTINGS_INPUT_INVALID"
	// ErrConnectorUnknown: the write would run over, or erase, an unknown outcome.
	ErrConnectorUnknown ConnectorRefusal = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	// ErrConnectorAuthority: another authority change holds or landed first.
	ErrConnectorAuthority ConnectorRefusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	// ErrConnectorAppUnknown: an app choice over an unknown outcome.
	ErrConnectorAppUnknown ConnectorRefusal = "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
	// ErrConnectorAppChanged: the app was chosen for another tunnel or generation.
	ErrConnectorAppChanged ConnectorRefusal = "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
	// ErrConnectorAppNotReady: no ready runtime of this build and these settings.
	ErrConnectorAppNotReady ConnectorRefusal = "CONNECTOR_APP_VERIFICATION_NOT_READY"
	// ErrConnectorExited: the tunnel client of the runtime ended.
	ErrConnectorExited ConnectorRefusal = "CONNECTOR_TUNNEL_EXITED"
	// ErrConnectorStop: the tunnel client runs, and what was asked needs it stopped.
	ErrConnectorStop ConnectorRefusal = "CONNECTOR_STOP_REQUIRED"
	// ErrConnectorClientStale and ErrConnectorClientUnsafe say why a stopped connector
	// cannot be resumed with the saved tunnel client.
	ErrConnectorClientStale  ConnectorRefusal = "TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE"
	ErrConnectorClientUnsafe ConnectorRefusal = "TUNNEL_CLIENT_EXECUTABLE_UNSAFE"
	// Why a start stops.
	ErrConnectorRunning ConnectorRefusal = "CONNECTOR_ALREADY_RUNNING"
	ErrConnectorFence   ConnectorRefusal = "COMPUTER_FENCE_UNHELD"
	// ErrConnectorWithheld: a change of the access is not known as saved, so nothing
	// is served until the owner makes it again.
	ErrConnectorWithheld        ConnectorRefusal = "SETTINGS_CHANGE_NOT_SAVED"
	ErrConnectorConfigure       ConnectorRefusal = "CONNECTOR_CONFIGURE_FAILED"
	ErrConnectorCredential      ConnectorRefusal = "CONNECTOR_CREDENTIAL_REQUIRED"
	ErrConnectorCredentialStore ConnectorRefusal = "CONNECTOR_CREDENTIAL_STORE_FAILED"
	ErrConnectorStart           ConnectorRefusal = "CONNECTOR_START_FAILED"
	ErrConnectorStopUnconfirmed ConnectorRefusal = "CONNECTOR_STOP_UNCONFIRMED"
	// ErrConnectorDisconnected: the owner stopped the connector and did not start it
	// since, so a folder change gives nothing back.
	ErrConnectorDisconnected   ConnectorRefusal = "CONNECTOR_STOPPED_BY_OWNER"
	ErrConnectorWorkspace      ConnectorRefusal = "CONNECTOR_WORKSPACE_REQUIRED"
	ErrConnectorWorkspaceLimit ConnectorRefusal = "CONNECTOR_WORKSPACE_LIMIT"
	ErrConnectorDoctor         ConnectorRefusal = "CONNECTOR_DOCTOR_FAILED"
	ErrConnectorUnreachable    ConnectorRefusal = "CONNECTOR_RUNTIME_UNREACHABLE"
	// Why a confirmed close did not settle recovery.
	ErrConnectorRecoveryPending   ConnectorRefusal = "CONNECTOR_RECOVERY_PENDING_OPERATION"
	ErrConnectorRecoveryAuthority ConnectorRefusal = "CONNECTOR_RECOVERY_AUTHORITY_UNAVAILABLE"
	ErrConnectorRecovery          ConnectorRefusal = "CONNECTOR_RECOVERY_UNAVAILABLE"
)

// IntentRefusal is a refusal of a read intent: nothing was granted, sent or changed; its text is the code itself.
type IntentRefusal string

func (c IntentRefusal) Error() string {
	return string(c)
}

// SettingsRefusal is a refusal of the settings, which are unchanged; its text is the code itself.
type SettingsRefusal string

func (c SettingsRefusal) Error() string {
	return string(c)
}

const (
	ErrClaudeFolderNotApproved SettingsRefusal = "CLAUDE_FOLDER_NOT_APPROVED"
	ErrClaudeFolderRequired    SettingsRefusal = "CLAUDE_FOLDER_REQUIRED"

	ErrSettingsInput SettingsRefusal = "SETTINGS_INPUT_INVALID"
	ErrRootProtected SettingsRefusal = "WORKSPACE_SELECTION_PROTECTED"
	ErrFolderMissing SettingsRefusal = "WORKSPACE_NOT_FOUND"
	ErrRootChanged   SettingsRefusal = "WORKSPACE_ROOT_CHANGED"
	// ErrCheckOutdated refuses the record of a check that a file effect of unknown
	// outcome overtook. The folder is checked again.
	ErrCheckOutdated SettingsRefusal = "WORKSPACE_VERIFICATION_FAILED"
	// ErrFoldersFull refuses a folder past the number a publication serves.
	ErrFoldersFull SettingsRefusal = "WORKSPACE_LIMIT_REACHED"
	// ErrSettingsConnectorUnknown refuses a change that would clear a connector outcome
	// which is still unknown.
	ErrSettingsConnectorUnknown SettingsRefusal = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	// ErrAuthorityMoved refuses a change that was decided over settings which are no
	// longer the saved ones.
	ErrAuthorityMoved SettingsRefusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	// ErrHostIncompatible refuses a Codex that proves less than the saved one, which
	// is still there.
	ErrHostIncompatible SettingsRefusal = "CODEX_HOST_INCOMPATIBLE"
)

// AuthorityFailure is classified and never authorizes automatic retry. Adapters preserve
// only allowlisted error codes, never raw native diagnostics or private paths.
type AuthorityFailure struct {
	Code              string
	Source            string
	Retry             string
	Stage             string
	Reason            string
	DiagnosticBinding string
	// Excluded says that an exclusion refuses the path, and not that no approved
	// folder holds it. Both carry AUTHORITY_PATH_DENIED.
	Excluded bool
}

func (f *AuthorityFailure) Error() string {
	return f.Code + " (" + f.Source + ")"
}

// Kind classifies the failure as a clean refusal, except for the closed set of
// codes whose meaning is an unknown or unconfirmed effect; a nil receiver is
// Unknown. It never authorizes retry: Retry stays "never".
func (f *AuthorityFailure) Kind() failure.Kind {
	if f == nil || unknownEffectCode(f.Code) {
		return failure.Unknown
	}
	return failure.Refused
}

// FailureCode is the stable machine code the desktop boundary reports; a nil
// receiver has none.
func (f *AuthorityFailure) FailureCode() string {
	if f == nil {
		return ""
	}
	return f.Code
}

// unknownEffectCode is closed: each code says the effect may have happened or
// could not be confirmed, so it is never a refusal (AGENTS.md, ADR-0002 section 9).
func unknownEffectCode(code string) bool {
	switch code {
	case "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
		// A connector publication may have taken effect but could not be confirmed.
		"COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN":
		return true
	}
	return false
}

// WorkspaceFailure is safe to cross the module boundary. No raw native error is exposed.
type WorkspaceFailure struct {
	Code              string
	Source            string
	Retry             string
	Stage             string
	Reason            string
	DiagnosticBinding string
	// Excluded says that an exclusion refuses the path.
	Excluded bool
}

func (f *WorkspaceFailure) Error() string {
	return f.Code + " (" + f.Source + ")"
}

// FolderFailure is a lower owner's refusal of a read, with its own code. Unknown says
// the call may not have reached its end.
type FolderFailure struct {
	Code    string
	Unknown bool
}

func (f *FolderFailure) Error() string { return f.Code }

// MutationBoundary marks an error the mutation contract maps at its boundary, as it
// maps the engine's own errors. Every other error passes it unchanged.
type MutationBoundary struct {
	Err error
}

func (e *MutationBoundary) Error() string {
	if e.Err == nil {
		return "connector_mutation_boundary"
	}
	return e.Err.Error()
}

func (e *MutationBoundary) Unwrap() error { return e.Err }

// MutationStateError is internal repository policy. A future app maps storage errors to
// COMPUTER_MUTATION_STORE_UNAVAILABLE; raw diagnostics never cross contracts.
type MutationStateError struct {
	Code string
}

func (e *MutationStateError) Error() string { return e.Code }

// PublicationRefusal is a refusal made before the call claimed or wrote anything, so its
// caller knows the request had no effect. It keeps the cause's text, identity
// and classification.
type PublicationRefusal struct {
	Cause error
}

func (r *PublicationRefusal) Error() string {
	return r.Cause.Error()
}

// Unwrap exposes the cause.
func (r *PublicationRefusal) Unwrap() error { return r.Cause }

// PublicationUncertain is a failure of an unknown root: whatever its cause says, an earlier
// or this call's own write has no confirmed outcome. Claimed reports that this
// call had claimed its own write: without it the call itself changed nothing.
type PublicationUncertain struct {
	Cause   error
	Claimed bool
}

func (u *PublicationUncertain) Error() string {
	return u.Cause.Error()
}

// Unwrap exposes the cause.
func (u *PublicationUncertain) Unwrap() error { return u.Cause }

// UnpublishedError is the failure of an Open which published nothing: every one
// before the first possible participant publication, and no other. It says
// nothing of an earlier Open, whose slot may be what refused this one.
type UnpublishedError struct {
	Cause error
}

func (e *UnpublishedError) Error() string {
	return e.Cause.Error()
}

func (e *UnpublishedError) Unwrap() error { return e.Cause }

// OpenError says how an open ended without a session.
type OpenError struct {
	// Code is the failure's own code, empty when it has none.
	Code string
	// Classified: the backend answered that it published nothing.
	Classified bool
	// Unknown: the session may have been published.
	Unknown bool
}

func (e *OpenError) Error() string {
	return "connector open: " + e.Code
}

// CodexFailure is a check that found nothing out. Version is that of an incompatible
// Codex, where one was read.
type CodexFailure struct {
	Code    CodexCode
	Version string
}

func (f *CodexFailure) Error() string {
	return string(f.Code)
}

// CodexCode is why a Codex was not found to be one, as the desktop has always
// spelled it.
type CodexCode string

const (
	CodexSelection    CodexCode = "CODEX_HOST_SELECTION_INVALID"
	CodexUnsafe       CodexCode = "CODEX_HOST_EXECUTABLE_UNSAFE"
	CodexStale        CodexCode = "CODEX_HOST_DISCOVERY_CANDIDATE_STALE"
	CodexFailed       CodexCode = "CODEX_HOST_PROBE_FAILED"
	CodexIncompatible CodexCode = "CODEX_HOST_INCOMPATIBLE"
)

// NativeRefusalReason contains safe pre-start policy/measurement classes only.
// It never carries a native message, path, argv, environment or retry advice.
type NativeRefusalReason string

const (
	RefusalAdmissionPolicy       NativeRefusalReason = "admission_policy"
	RefusalConfinementPolicy     NativeRefusalReason = "confinement_policy"
	RefusalExecutableIntegrity   NativeRefusalReason = "executable_integrity"
	RefusalWorkspaceRootIdentity NativeRefusalReason = "workspace_root_identity"
	RefusalCwdFence              NativeRefusalReason = "cwd_fence"
	RefusalDirectoryPolicy       NativeRefusalReason = "directory_policy"
	RefusalFilesystemPolicy      NativeRefusalReason = "filesystem_policy"
	RefusalRuntimeIntegrity      NativeRefusalReason = "runtime_integrity"
	RefusalHelperPreflight       NativeRefusalReason = "helper_preflight"
	RefusalUnclassified          NativeRefusalReason = "unclassified"
)

// ParseNativeRefusalReason fails closed for absent, future or malformed input.
func ParseNativeRefusalReason(value string) NativeRefusalReason {
	if reason := NativeRefusalReason(value); reason.Valid() {
		return reason
	}
	return RefusalUnclassified
}

// Valid reports membership without classifying an unknown reason.
func (reason NativeRefusalReason) Valid() bool {
	switch reason {
	case RefusalAdmissionPolicy, RefusalConfinementPolicy, RefusalExecutableIntegrity, RefusalWorkspaceRootIdentity, RefusalCwdFence, RefusalDirectoryPolicy, RefusalFilesystemPolicy, RefusalRuntimeIntegrity, RefusalHelperPreflight, RefusalUnclassified:
		return true
	default:
		return false
	}
}

// NativeFailure classifies a one-attempt boundary result without disclosing OS
// errors/paths. Unknown is irreversible here; it never authorizes another effect.
type NativeFailure struct {
	Reason  NativeRefusalReason
	Unknown bool
	// FilesystemUnsupported is a measured pre-start class mismatch, not an OS message.
	FilesystemUnsupported bool
}

func (e *NativeFailure) Error() string { return "PROCESS_NATIVE_UNAVAILABLE" }

// ProcessFailure is the classified outcome of a process across preparation and execution.
type ProcessFailure struct {
	NativeRefusalReason NativeRefusalReason
	Code                string
	Unknown             bool
}

func (e *ProcessFailure) Error() string { return e.Code }

// MutationRefusal is a refused or unknown mutation with its retry class.
type MutationRefusal struct {
	Code   string
	Source string
	Retry  string
}

func (f *MutationRefusal) Error() string {
	return f.Code + " (" + f.Source + ")"
}
