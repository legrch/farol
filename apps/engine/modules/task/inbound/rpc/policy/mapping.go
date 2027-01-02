package policy

import (
	"encoding/json"
	"errors"

	policysvc "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
)

// errStatus is a catalogue in a state that has no spelling.
var errStatus = errors.New("a runtime catalogue of an unknown status")

// view is the description of a catalogue as its answer spells it.
type view struct {
	Harness     string            `json:"harness"`
	Catalogue   runtimeCatalogue  `json:"catalogue"`
	ConfigError *string           `json:"configError"`
	Configured  []configuredModel `json:"configured"`
}

type runtimeCatalogue struct {
	Status     string
	Source     string
	Scope      string
	ObservedAt int64
	Models     []runtimeModel
	Code       string
}

type runtimeModel struct {
	ID               string   `json:"id"`
	Model            string   `json:"model"`
	DisplayName      string   `json:"displayName"`
	Hidden           bool     `json:"hidden"`
	SupportedEfforts []string `json:"supportedEfforts"`
	DefaultEffort    *string  `json:"defaultEffort,omitempty"`
}

type configuredModel struct {
	Alias           string  `json:"alias"`
	Model           string  `json:"model"`
	DefaultEffort   *string `json:"defaultEffort,omitempty"`
	Available       string  `json:"available"`
	EffortAvailable *bool   `json:"effortAvailable"`
}

// MarshalJSON emits only the fields of the observed discriminated state.
func (c runtimeCatalogue) MarshalJSON() ([]byte, error) {
	if c.Status == "unavailable" {
		return json.Marshal(struct {
			Status string `json:"status"`
			Code   string `json:"code"`
		}{c.Status, c.Code})
	}
	if c.Status != "ready" {
		return nil, errStatus
	}
	models := c.Models
	if models == nil {
		models = make([]runtimeModel, 0)
	}
	return json.Marshal(struct {
		Status     string         `json:"status"`
		Source     string         `json:"source"`
		Scope      string         `json:"scope"`
		ObservedAt int64          `json:"observedAt"`
		Models     []runtimeModel `json:"models"`
	}{c.Status, c.Source, c.Scope, c.ObservedAt, models})
}

// viewed maps the owner's description; its lists are written even when empty.
func viewed(result *policysvc.DescribePolicyResult) view {
	observed := result.Catalogue
	out := view{
		Harness:     result.Harness,
		ConfigError: result.ConfigError,
		Configured:  make([]configuredModel, 0, len(result.Configured)),
		Catalogue: runtimeCatalogue{
			Status:     observed.Status,
			Source:     observed.Source,
			Scope:      observed.Scope,
			ObservedAt: observed.ObservedAt,
			Code:       observed.Code,
			Models:     make([]runtimeModel, 0, len(observed.Models)),
		},
	}
	for _, model := range observed.Models {
		out.Catalogue.Models = append(out.Catalogue.Models, runtimeModel{
			ID:               model.ID,
			Model:            model.Model,
			DisplayName:      model.DisplayName,
			Hidden:           model.Hidden,
			SupportedEfforts: append(make([]string, 0, len(model.SupportedEfforts)), model.SupportedEfforts...),
			DefaultEffort:    model.DefaultEffort,
		})
	}
	for _, model := range result.Configured {
		out.Configured = append(out.Configured, configuredModel{
			Alias:           model.Alias,
			Model:           model.Model,
			DefaultEffort:   model.DefaultEffort,
			Available:       model.Available,
			EffortAvailable: model.EffortAvailable,
		})
	}
	return out
}
