package codex

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// RuntimeCatalogue is an observation, never policy or execution authority.
// Status is ready or unavailable; only fields belonging to that state are set.
type RuntimeCatalogue struct {
	Status     string
	Source     string
	Scope      string
	ObservedAt int64
	Models     []RuntimeModel
	Code       string
}

type RuntimeModel struct {
	ID               string
	Model            string
	DisplayName      string
	Hidden           bool
	SupportedEfforts []string
	DefaultEffort    *string
	// Default says that the runtime would take this model when none is named.
	Default bool
}

// DefaultModel is the one visible model that the runtime marks as its default.
// None, or more than one, is refused: a place in the list says nothing.
func DefaultModel(models []RuntimeModel) (RuntimeModel, error) {
	marked := func(m RuntimeModel) bool { return m.Default && !m.Hidden }
	first := slices.IndexFunc(models, marked)
	if first < 0 || slices.ContainsFunc(models[first+1:], marked) {
		return RuntimeModel{}, task.ErrAgentModel
	}
	return models[first], nil
}
