package capability

type TaskSettingsPolicyKind uint8

const (
	TaskSettingsPolicyValid TaskSettingsPolicyKind = iota
	TaskSettingsPolicyMissing
	TaskSettingsPolicyInvalid
)

type TaskSettingsPolicyIdentity struct {
	Kind   TaskSettingsPolicyKind
	SHA256 string
}

// TaskSettingsPolicyIdentityResolver identifies the complete semantic policy,
// including unsupported harnesses, without selecting or executing one. Errors
// mean unavailable, never missing/invalid. Implementations are deterministic,
// concurrency safe, perform no IO and retain no input. Trusted composition
// supplies non-panicking adapters, never typed nils.
type TaskSettingsPolicyIdentityResolver interface {
	IdentifyTaskPolicy([]byte) (TaskSettingsPolicyIdentity, error)
}
