package settings

import (
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

const MaxSnapshotBytes = 1 << 20

const Invalid = "TASK_CURRENT_SETTINGS_INVALID"

const Unavailable = "TASK_CURRENT_SETTINGS_UNAVAILABLE"

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

type Service struct {
	decoder    client.TaskCurrentSettingsDecoder
	policy     capability.TaskSettingsPolicyIdentityResolver
	comparator capability.TaskSettingsComparator
}

func New(decoder client.TaskCurrentSettingsDecoder, policy capability.TaskSettingsPolicyIdentityResolver, comparator capability.TaskSettingsComparator) *Service {
	return &Service{decoder: decoder, policy: policy, comparator: comparator}
}
