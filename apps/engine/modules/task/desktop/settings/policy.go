package settings

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
)

var errSettingsUnavailable = errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")

// Independent owning-app values are mapped through the consumer-owned port.
type policy struct{ service *modelapp.Service }

// Policy answers the comparison owner's policy port from the policy owner.
func Policy(service *modelapp.Service) capability.TaskSettingsPolicyIdentityResolver {
	return policy{service}
}

func (a policy) IdentifyTaskPolicy(raw []byte) (capability.TaskSettingsPolicyIdentity, error) {
	// The consumer port carries no context and Identity reads none.
	identity, err := a.service.Identity(context.Background(), modelapp.IdentityQuery{Config: raw})
	if err != nil {
		return capability.TaskSettingsPolicyIdentity{}, err
	}
	var kind capability.TaskSettingsPolicyKind
	switch identity.Status {
	case modelapp.Ready:
		kind = capability.TaskSettingsPolicyValid
	case modelapp.ConfigMissing:
		kind = capability.TaskSettingsPolicyMissing
	case modelapp.ConfigInvalid:
		kind = capability.TaskSettingsPolicyInvalid
	default:
		return capability.TaskSettingsPolicyIdentity{}, errSettingsUnavailable
	}
	return capability.TaskSettingsPolicyIdentity{Kind: kind, SHA256: identity.ConfigSHA256}, nil
}
