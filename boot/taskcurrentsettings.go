package boot

import (
	"errors"

	taskport "github.com/legrch/farol/modules/task/app/port"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
)

// Root maps independent owning-app values through the consumer-owned port.
type taskSettingsIdentity struct{ policy *modelapp.Service }

func (a taskSettingsIdentity) IdentifyTaskPolicy(raw []byte) (taskport.TaskSettingsPolicyIdentity, error) {
	identity := a.policy.Identity(raw)
	var kind taskport.TaskSettingsPolicyKind
	switch identity.Status {
	case modelapp.Ready:
		kind = taskport.TaskSettingsPolicyValid
	case modelapp.ConfigMissing:
		kind = taskport.TaskSettingsPolicyMissing
	case modelapp.ConfigInvalid:
		kind = taskport.TaskSettingsPolicyInvalid
	default:
		return taskport.TaskSettingsPolicyIdentity{}, errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")
	}
	return taskport.TaskSettingsPolicyIdentity{Kind: kind, SHA256: identity.ConfigSHA256}, nil
}
