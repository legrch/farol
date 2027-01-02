package settings

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// CodeUnavailable is the code of an error that no rule ruled.
const CodeUnavailable = "SETTINGS_UNAVAILABLE"

// refusals are what a rule may answer with. Another one means the rule
// could not read the request: no rule ruled.
var refusals = map[string]bool{
	string(domain.ErrClaudeFolderRequired):     true,
	string(domain.ErrClaudeFolderNotApproved):  true,
	string(domain.ErrSettingsInput):            true,
	string(domain.ErrAuthorityMoved):           true,
	string(domain.ErrSettingsConnectorUnknown): true,
	string(domain.ErrRootProtected):            true,
	string(domain.ErrFolderMissing):            true,
	string(domain.ErrRootChanged):              true,
	string(domain.ErrFoldersFull):              true,
	string(domain.ErrCheckOutdated):            true,
	string(domain.ErrHostIncompatible):         true,
	string(domain.ErrConnectorAppUnknown):      true,
	string(domain.ErrConnectorAppChanged):      true,
}

// RuleCode is the refusal of a rule as the desktop knows it.
func RuleCode(err error) string {
	var choice domain.SettingsRefusal
	var record domain.ConnectorRefusal
	switch {
	case errors.As(err, &choice) && refusals[string(choice)]:
		return string(choice)
	case errors.As(err, &record) && refusals[string(record)]:
		return string(record)
	}
	return CodeUnavailable
}
