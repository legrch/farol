package capability

import (
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
)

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

// TaskSettingsProjection holds the saved facts that decide whether settings
// changed. Unselected and inert facts are left out by the application.
type TaskSettingsProjection struct {
	Status              string
	Policy              TaskSettingsPolicyIdentity
	NativeHosts         clientport.TaskCurrentNativeHosts
	ComputerID          string
	ComputerGeneration  string
	SelectedWorkspaceID *string
	Unique              bool
	Workspaces          []source.Workspace
	Setup               clientport.TaskCurrentSetup
}

// TaskSettingsComparator compares saved facts by their canonical form, in which
// map order does not matter and an absent value differs from an empty one.
// Errors mean a saved value has no canonical form. Implementations are
// deterministic, concurrency safe, perform no IO, retain no input and do not
// change it.
type TaskSettingsComparator interface {
	// WorkspaceKey orders workspaces; equal keys mean equal saved facts.
	WorkspaceKey(source.Workspace) (string, error)
	Equal(EqualParams) (bool, error)
}

type EqualParams struct {
	Before    TaskSettingsProjection
	Candidate TaskSettingsProjection
}
