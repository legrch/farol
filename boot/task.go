package boot

import (
	"errors"

	"github.com/legrch/farol/transport/desktop"
)

// taskMethods is the Task half of the serve registry: model policy, model
// catalogue and current settings. They need no native runtime, so a launch-less
// serve registers them too. Any shared name refuses the whole registry.
func taskMethods() (map[string]desktop.Method, error) {
	methods, err := desktop.Merge(taskModelPolicyMethods(), taskModelCatalogueMethods(), taskCurrentSettingsMethods())
	if err != nil {
		return nil, errors.New("task_method_conflict")
	}
	return methods, nil
}
