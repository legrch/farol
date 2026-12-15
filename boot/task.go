package boot

import (
	"errors"

	settingsapp "github.com/legrch/farol/modules/task/app/services/currentsettings"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
	settingsct "github.com/legrch/farol/modules/task/contracts/currentsettings"
	modelct "github.com/legrch/farol/modules/task/contracts/modelpolicy"
	catalogue "github.com/legrch/farol/modules/task/desktop/catalogue"
	"github.com/legrch/farol/modules/task/desktop/settings"
	settingsnative "github.com/legrch/farol/modules/task/infra/currentsettings"
	modelnative "github.com/legrch/farol/modules/task/infra/modelpolicy"
	"github.com/legrch/farol/transport/desktop"
)

// taskMethods is the Task half of the serve registry: model policy, model
// catalogue and current settings. They need no native runtime, so a launch-less
// serve registers them too. Any shared name refuses the whole registry.
func taskMethods() (map[string]desktop.Method, error) {
	decoder := modelnative.JSONDecoder{}
	service := modelapp.New(decoder, modelnative.SHA256Digester{}, []string{"codex"})
	current := settingsct.New(settingsapp.New(settingsnative.JSONDecoder{}, taskSettingsIdentity{service}))
	methods, err := desktop.Merge(taskModelPolicyMethods(), catalogue.Methods(modelct.NewCatalogue(service, decoder)), settings.Methods(current))
	if err != nil {
		return nil, errors.New("task_method_conflict")
	}
	return methods, nil
}
