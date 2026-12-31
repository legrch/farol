package settings

import (
	"errors"

	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Refusal is a known refusal: the settings are unchanged.
type Refusal string

func (r Refusal) Error() string {
	return string(r)
}

const (
	InputInvalid  Refusal = "SETTINGS_INPUT_INVALID"
	RootProtected Refusal = "WORKSPACE_SELECTION_PROTECTED"
	FolderMissing Refusal = "WORKSPACE_NOT_FOUND"
	RootChanged   Refusal = "WORKSPACE_ROOT_CHANGED"
	// CheckOutdated refuses the record of a check that a file effect of unknown
	// outcome overtook. The folder is checked again.
	CheckOutdated Refusal = "WORKSPACE_VERIFICATION_FAILED"
	// FoldersFull refuses a folder past the number a publication serves.
	FoldersFull Refusal = "WORKSPACE_LIMIT_REACHED"
	// ConnectorUnknown refuses a change that would clear a connector outcome
	// which is still unknown.
	ConnectorUnknown Refusal = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
	// AuthorityMoved refuses a change that was decided over settings which are no
	// longer the saved ones.
	AuthorityMoved Refusal = "AUTHORITY_CHANGE_IN_PROGRESS"
	// HostIncompatible refuses a Codex that proves less than the saved one, which
	// is still there.
	HostIncompatible Refusal = "CODEX_HOST_INCOMPATIBLE"
)

// CodeUnavailable is the code of an error that no rule ruled.
const CodeUnavailable = "SETTINGS_UNAVAILABLE"

// refusals are what a rule may answer with. Another one means the rule
// could not read the request: no rule ruled.
var refusals = map[string]bool{
	string(InputInvalid): true, string(AuthorityMoved): true, string(ConnectorUnknown): true,
	string(RootProtected): true, string(FolderMissing): true, string(RootChanged): true,
	string(FoldersFull): true, string(CheckOutdated): true, string(HostIncompatible): true,
	string(connector.RefusedAppUnknown): true, string(connector.RefusedAppChanged): true,
}

// RuleCode is the refusal of a rule as the desktop knows it.
func RuleCode(err error) string {
	var choice Refusal
	var record connector.Refusal
	switch {
	case errors.As(err, &choice) && refusals[string(choice)]:
		return string(choice)
	case errors.As(err, &record) && refusals[string(record)]:
		return string(record)
	}
	return CodeUnavailable
}
