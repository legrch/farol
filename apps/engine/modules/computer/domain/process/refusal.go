package process

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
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

// Failure preserves the classified process outcome across preparation and execution.
type Failure struct {
	NativeRefusalReason NativeRefusalReason
	Code                string
	Unknown             bool
}

func (e *Failure) Error() string { return e.Code }

// Preparation classifies a refused preparation. It never discloses an
// underlying message, command, path or source: only these closed facts cross
// the selection wrappers. Uncertain outcomes stay uncertain, and no
// classification grants permission to retry. Classifying twice changes
// nothing. deadline and cancelled are the errors of an ended context, which the
// caller names.
func Preparation(err, deadline, cancelled error) error {
	code, unsure := "PROCESS_PREPARATION_UNAVAILABLE", false
	var reason NativeRefusalReason
	var service *Failure
	var denied *domain.AuthorityFailure
	var native *NativeFailure
	switch {
	case errors.As(err, &service) && service != nil:
		code, unsure, reason = service.Code, service.Unknown, service.NativeRefusalReason
	case errors.As(err, &denied) && denied != nil:
		code = denied.Code
	case errors.As(err, &native) && native != nil:
		unsure = native.Unknown
		if native.FilesystemUnsupported {
			code = "PROCESS_FILESYSTEM_UNSUPPORTED"
		}
		if unsure {
			code = "PROCESS_OUTCOME_UNKNOWN"
		}
	case errors.Is(err, deadline):
		code = "PROCESS_PREPARATION_DEADLINE"
	case errors.Is(err, cancelled):
		code = "PROCESS_CANCELLED"
	}
	switch code {
	case "PROCESS_PREPARATION_UNAVAILABLE", "PROCESS_PREPARATION_POLICY_MISMATCH", "PROCESS_FILESYSTEM_UNSUPPORTED",
		"PROCESS_PREPARATION_WORKSPACE_STALE", "PROCESS_PREPARATION_SCOPE_REFUSED",
		"PROCESS_PREPARATION_DEADLINE", "PROCESS_PREPARATION_AUTHORIZATION_CHANGED",
		"PROCESS_CANCELLED", "PROCESS_NATIVE_REFUSED", "PROCESS_PREPARATION_UNKNOWN", "PROCESS_OUTCOME_UNKNOWN",
		"AUTHORITY_EXPIRED", "AUTHORITY_OWNER_MISMATCH", "AUTHORITY_TASK_MISMATCH",
		"AUTHORITY_COMPUTER_MISMATCH", "AUTHORITY_INFLATION_DENIED", "AUTHORITY_NETWORK_DENIED",
		"AUTHORITY_CAPABILITY_DENIED", "AUTHORITY_COMMAND_DENIED", "AUTHORITY_PATH_DENIED",
		"AUTHORITY_MUTATION_OWNERSHIP_DENIED", "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
		"COMPUTER_PARTICIPANT_NOT_FOUND", "COMPUTER_APPROVAL_NOT_FOUND", "WORKSPACE_REQUEST_CANCELLED":
	default:
		code = "PROCESS_PREPARATION_UNAVAILABLE"
		if unsure {
			code = "PROCESS_OUTCOME_UNKNOWN"
		}
	}
	return &Failure{Code: code, Unknown: unsure, NativeRefusalReason: reason}
}

// Refused maps one engine call's error to a process Failure: an authority
// refusal keeps its closed code as a refusal.
func Refused(err error) error {
	if denied, ok := Classify(err).(*domain.AuthorityFailure); ok {
		return &Failure{Code: denied.Code}
	}
	return Classify(err)
}

// Classify maps an error of one engine call: a process Failure and an
// authority refusal with a closed code keep their meaning, and anything else is an unknown, unavailable process.
func Classify(err error) error {
	var local *Failure
	var native *domain.AuthorityFailure
	if errors.As(err, &local) {
		return local
	}
	if errors.As(err, &native) && validCode(native.Code) {
		return native
	}
	return &Failure{Code: "PROCESS_UNAVAILABLE", Unknown: true}
}

// validCode accepts a closed public code: upper-case letters, then letters,
// digits and underscores, at most 120 bytes.
func validCode(value string) bool {
	if len(value) < 1 || len(value) > 120 {
		return false
	}
	for i, ch := range value {
		if !(ch >= 'A' && ch <= 'Z' || i > 0 && (ch >= '0' && ch <= '9' || ch == '_')) {
			return false
		}
	}
	return true
}
