package policy

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
)

var errSettingsUnavailable = errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")

// Identities answers the policy port of the settings comparison from the policy
// service.
type Identities struct{ Policy *Service }

var _ capability.TaskSettingsPolicyIdentityResolver = Identities{}

// IdentifyTaskPolicy names what a saved policy is.
func (a Identities) IdentifyTaskPolicy(raw []byte) (capability.TaskSettingsPolicyIdentity, error) {
	// The consumer port carries no context and Identity reads none.
	identity, err := a.Policy.Identity(context.Background(), IdentityQuery{Config: raw})
	if err != nil {
		return capability.TaskSettingsPolicyIdentity{}, err
	}
	var kind capability.TaskSettingsPolicyKind
	switch identity.Status {
	case Ready:
		kind = capability.TaskSettingsPolicyValid
	case ConfigMissing:
		kind = capability.TaskSettingsPolicyMissing
	case ConfigInvalid:
		kind = capability.TaskSettingsPolicyInvalid
	default:
		return capability.TaskSettingsPolicyIdentity{}, errSettingsUnavailable
	}
	return capability.TaskSettingsPolicyIdentity{Kind: kind, SHA256: identity.ConfigSHA256}, nil
}
