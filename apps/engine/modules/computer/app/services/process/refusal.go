package process

import processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"

// The refusal class lives in the domain, which every native producer may use;
// these names stay for the process owners and the content-pinned producers.
type (
	NativeRefusalReason = processdomain.NativeRefusalReason
	NativeFailure       = processdomain.NativeFailure
)

const (
	RefusalAdmissionPolicy       = processdomain.RefusalAdmissionPolicy
	RefusalConfinementPolicy     = processdomain.RefusalConfinementPolicy
	RefusalExecutableIntegrity   = processdomain.RefusalExecutableIntegrity
	RefusalWorkspaceRootIdentity = processdomain.RefusalWorkspaceRootIdentity
	RefusalCwdFence              = processdomain.RefusalCwdFence
	RefusalDirectoryPolicy       = processdomain.RefusalDirectoryPolicy
	RefusalFilesystemPolicy      = processdomain.RefusalFilesystemPolicy
	RefusalRuntimeIntegrity      = processdomain.RefusalRuntimeIntegrity
	RefusalHelperPreflight       = processdomain.RefusalHelperPreflight
	RefusalUnclassified          = processdomain.RefusalUnclassified
)

// ParseNativeRefusalReason fails closed for absent, future or malformed input.
func ParseNativeRefusalReason(value string) NativeRefusalReason {
	return processdomain.ParseNativeRefusalReason(value)
}
