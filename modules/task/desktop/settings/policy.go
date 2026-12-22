package settings

import (
	"errors"

	"github.com/legrch/farol/modules/task/app/port"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
)

// Independent owning-app values are mapped through the consumer-owned port.
type policy struct{ service *modelapp.Service }

// Policy answers the comparison owner's policy port from the policy owner.
func Policy(service *modelapp.Service) port.TaskSettingsPolicyIdentityResolver {
	return policy{service}
}

func (a policy) IdentifyTaskPolicy(raw []byte) (port.TaskSettingsPolicyIdentity, error) {
	identity := a.service.Identity(raw)
	var kind port.TaskSettingsPolicyKind
	switch identity.Status {
	case modelapp.Ready:
		kind = port.TaskSettingsPolicyValid
	case modelapp.ConfigMissing:
		kind = port.TaskSettingsPolicyMissing
	case modelapp.ConfigInvalid:
		kind = port.TaskSettingsPolicyInvalid
	default:
		return port.TaskSettingsPolicyIdentity{}, errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")
	}
	return port.TaskSettingsPolicyIdentity{Kind: kind, SHA256: identity.ConfigSHA256}, nil
}
