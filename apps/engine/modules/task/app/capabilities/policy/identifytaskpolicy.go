package policy

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
)

var errSettingsUnavailable = errors.New("TASK_CURRENT_SETTINGS_UNAVAILABLE")

// IdentifyTaskPolicy includes unsupported harnesses without choosing a model.
func (c *Capability) IdentifyTaskPolicy(raw []byte) (capability.TaskSettingsPolicyIdentity, error) {
	p, status := c.snapshot(context.Background(), raw)
	switch status {
	case policy.ConfigMissing:
		return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyMissing}, nil
	case policy.ConfigInvalid:
		return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyInvalid}, nil
	case policy.Ready:
		if hash, ok := c.identity(*p); ok {
			return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyValid, SHA256: hash}, nil
		}
	}
	return capability.TaskSettingsPolicyIdentity{}, errSettingsUnavailable
}
