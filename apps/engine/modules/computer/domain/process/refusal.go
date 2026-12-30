package process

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
