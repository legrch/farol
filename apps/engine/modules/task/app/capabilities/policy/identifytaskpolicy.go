package policy

import (
	"context"
	"errors"

	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

var errSettingsUnavailable = errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")

// IdentifyTaskPolicy includes unsupported harnesses without choosing a model.
func (c *Capability) IdentifyTaskPolicy(raw []byte) (capabilityport.TaskSettingsPolicyIdentity, error) {
	p, status := c.snapshot(context.Background(), raw)
	switch status {
	case policy.ConfigMissing:
		return capabilityport.TaskSettingsPolicyIdentity{Kind: capabilityport.TaskSettingsPolicyMissing}, nil
	case policy.ConfigInvalid:
		return capabilityport.TaskSettingsPolicyIdentity{Kind: capabilityport.TaskSettingsPolicyInvalid}, nil
	case policy.Ready:
		if hash, ok := c.identity(*p); ok {
			return capabilityport.TaskSettingsPolicyIdentity{
				Kind:   capabilityport.TaskSettingsPolicyValid,
				SHA256: hash,
			}, nil
		}
	}
	return capabilityport.TaskSettingsPolicyIdentity{}, errSettingsUnavailable
}
