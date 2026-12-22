package boot

import (
	"errors"

	wire "github.com/legrch/farol/gen/desktop/v1"
	settingsapp "github.com/legrch/farol/modules/task/app/services/currentsettings"
	modelapp "github.com/legrch/farol/modules/task/app/services/modelpolicy"
	controlct "github.com/legrch/farol/modules/task/contracts/control"
	settingsct "github.com/legrch/farol/modules/task/contracts/currentsettings"
	modelct "github.com/legrch/farol/modules/task/contracts/modelpolicy"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/modules/task/desktop/model"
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
	methods, err := desktop.Merge(model.Methods(modelct.New(service), modelct.NewCatalogue(service, decoder)), settings.Methods(current))
	if err != nil {
		return nil, errors.New("task_method_conflict")
	}
	return methods, nil
}

// TaskSurface pairs the delegation surface with the profile the selector reads
// and the address map the surface retains its selections in.
type TaskSurface struct {
	*delegation.Surface[CodexTaskTurn]
	profile *TaskProfile
	handles map[string]*delegation.Ingress
}

func NewTaskSurface(profile *TaskProfile) (*TaskSurface, error) {
	handles := make(map[string]*delegation.Ingress)
	surface, err := delegation.NewSurface[CodexTaskTurn](profile, handles)
	if err != nil {
		return nil, err
	}
	return &TaskSurface{surface, profile, handles}, nil
}

// NewTaskIngress builds the selected runtime and hands its contracts and values
// to the delegation adapter.
func NewTaskIngress(in TaskRuntimeInputs, parent controlct.Parent) (*delegation.Ingress, error) {
	if err := delegation.CheckParent(parent); err != nil {
		return nil, err
	}
	runtime, err := NewTaskRuntime(in)
	if err != nil {
		return nil, err
	}
	return delegation.New(delegation.Selected{Admission: runtime.Admission(), Control: runtime.Control(), Observation: runtime.Observation(), Scope: in.Route.Selection(), Binding: in.Binding, Parent: parent})
}

// The selected Codex read still answers in the delegation adapter's wire shapes.
func taskWireBinding(b controlct.Binding) wire.TaskBinding { return delegation.WireBinding(b) }

func taskWireOutcome(shape string, value any) (*desktop.Outcome, error) {
	return delegation.WireOutcome(shape, value)
}
