// Package source derives saved Task source metadata without authority,
// IO, ambient clocks, catalogue selection or execution. Full ProductSettings
// parsing remains at the transport boundary; reduced facts cannot certify
// omitted Settings fields.
package source

const (
	MaxSnapshotBytes = 1 << 20
	Invalid          = "TASK_CURRENT_SOURCE_INVALID"
	Unavailable      = "TASK_CURRENT_SOURCE_UNAVAILABLE"
	Available        = "available"
	Absent           = "absent"
)

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

type Root struct {
	Path               string
	Device             string
	Inode              string
	GitCommonDirectory string
}
type Followup struct {
	Kind             string
	Protocol         string
	BaseSchemaSHA256 string
	SchemaSHA256     string
}
type CodexSource struct {
	ProjectID                  string
	WorkspaceID                string
	Project                    Root
	Writer                     Root
	ModelAlias                 string
	Model                      string
	Effort                     *string
	ConfigDigest               string
	ExecutablePath             string
	ExecutableSHA256           string
	Protocol                   string
	BaseSchemaSHA256           string
	HandoffSchemaSHA256        string
	Followup                   *Followup
	SocketPath                 string
	ExpectedCodexHome          string
	Sandbox                    string
	ApprovalPolicy             string
	GrantedAt                  string
	ExpiresAt                  string
	HostGeneration             string
	ComputerGeneration         string
	GrantHostGeneration        string
	GrantComputerGeneration    string
	VerifiedWorkspaceID        string
	VerifiedComputerGeneration string
	Access                     string
	ProjectBoundCreateStatus   bool
	// Control is the route's: without it the owner approved seeing only.
	Control bool
}
type ReadReference struct {
	ThreadID string
	TurnID   string
}
type ResolveResult struct {
	Status string
	Source *CodexSource
	Read   *ReadReference
}
