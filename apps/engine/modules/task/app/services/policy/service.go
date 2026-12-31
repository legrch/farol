// Package policy resolves configured Task model choices without executing
// a harness or inferring catalogue, account or permission facts.
package policy

import (
	"context"
	"errors"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const MaxPolicyBytes = 1 << 20
const MaxSelectionBytes = 4096

type Status string

const (
	Ready              Status = "ready"
	ConfigMissing      Status = "config-missing"
	ConfigInvalid      Status = "config-invalid"
	SelectionInvalid   Status = "selection-invalid"
	HarnessMissing     Status = "harness-missing"
	HarnessUnsupported Status = "harness-unsupported"
	ModelMissing       Status = "model-missing"
	Unavailable        Status = "unavailable"
)

type Selection struct {
	Harness    string
	ModelAlias string
	Model      string
	Effort     *string
}

type Service struct {
	decoder   client.TaskModelPolicyDecoder
	digester  client.TaskModelPolicyDigester
	supported []string
	catalogue client.TaskModelCatalogueDecoder
}

// Providers are the harnesses that Farol may ask a model of, as New takes them.
// Every call answers a list of its own.
func Providers() []string {
	return []string{string(task.Codex)}
}

// New receives trusted, concurrency-safe adapters; their interface values must
// not contain nil concrete pointers. An absent interface fails unavailable.
func New(decoder client.TaskModelPolicyDecoder, digester client.TaskModelPolicyDigester, supportedHarnesses []string) *Service {
	supported := make([]string, len(supportedHarnesses))
	for i, value := range supportedHarnesses {
		supported[i] = strings.Clone(value)
	}
	return &Service{decoder: decoder, digester: digester, supported: supported}
}

func validPolicy(p client.TaskModelPolicy) bool {
	if !taskName(p.DefaultHarness) || len(p.Harnesses) < 1 || len(p.Harnesses) > 16 {
		return false
	}
	if _, ok := p.Harnesses[p.DefaultHarness]; !ok {
		return false
	}
	for name, h := range p.Harnesses {
		if !taskName(name) || !taskName(h.DefaultModel) || len(h.Models) < 1 || len(h.Models) > 64 {
			return false
		}
		if _, ok := h.Models[h.DefaultModel]; !ok {
			return false
		}
		for alias, m := range h.Models {
			if !taskName(alias) || !runtimeModel(m.Model) || !optional(m.DefaultEffort, effortName) {
				return false
			}
		}
	}
	return true
}

func optional(v *string, valid func(string) bool) bool {
	return v == nil || valid(*v)
}

func lowerDigit(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}

func taskName(s string) bool {
	if len(s) < 1 || len(s) > 80 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 1; i < len(s); i++ {
		if lowerDigit(s[i]) {
			continue
		}
		if (s[i] != '-' && s[i] != '_' && s[i] != '.') || i+1 == len(s) || !lowerDigit(s[i+1]) {
			return false
		}
	}
	return true
}
func effortName(s string) bool {
	if len(s) < 1 || len(s) > 40 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !lowerDigit(c) && !(c >= 'A' && c <= 'Z') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}
func runtimeModel(s string) bool {
	if len(s) < 1 || len(s) > 120 {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if !lowerDigit(c) && !(c >= 'A' && c <= 'Z') && c != '_' && c != '-' && c != '.' && c != '/' {
			return false
		}
	}
	return true
}

// NewCatalogue is the same policy owner joined to the runtime catalogue decoder
// that Describe reads. A missing owner stays missing.
func NewCatalogue(service *Service, catalogue client.TaskModelCatalogueDecoder) *Service {
	if service == nil {
		return nil
	}
	joined := *service
	joined.catalogue = catalogue
	return &joined
}

// Models answers the model port of the current source from the policy service.
type Models struct{ Policy *Service }

var _ capability.TaskSourceModelResolver = Models{}

// ResolveTaskSourceModel resolves the Codex model that a saved policy gives.
func (a Models) ResolveTaskSourceModel(ctx context.Context, raw []byte) (capability.TaskSourceModelResolution, error) {
	if ctx == nil || ctx.Err() != nil || a.Policy == nil {
		return capability.TaskSourceModelResolution{}, domain.ErrUnavailable
	}
	resolved, err := a.Policy.Resolve(ctx, ResolveQuery{Config: raw, Selection: []byte(`{"harness":"codex"}`)})
	if ctx.Err() != nil || err != nil {
		return capability.TaskSourceModelResolution{}, domain.ErrUnavailable
	}
	out := capability.TaskSourceModelResolution{Status: string(resolved.Status)}
	if resolved.Selection != nil {
		x := resolved.Selection
		out.Selection = &source.Selection{Harness: x.Harness, ModelAlias: x.ModelAlias, Model: x.Model, ConfigSHA256: resolved.ConfigSHA256}
		if x.Effort != nil {
			value := *x.Effort
			out.Selection.Effort = &value
		}
	}
	return out, nil
}

// AgentModels answers the model port of agents from the policy service.
type AgentModels struct{ Policy *Service }

var _ capability.AgentModel = AgentModels{}

// Effective is the Effective use case as the port asks it.
func (a AgentModels) Effective(ctx context.Context, config []byte, models []codex.RuntimeModel) (source.Selection, error) {
	if a.Policy == nil {
		return source.Selection{}, domain.ErrUnavailable
	}
	effective, err := a.Policy.Effective(ctx, EffectiveQuery{Config: config, Models: models})
	if err != nil {
		return source.Selection{}, err
	}
	return effective.Selection, nil
}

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

const maxCatalogueBytes = 1 << 20
const catalogueInvalid = "TASK_MODEL_CATALOGUE_INVALID"
const CatalogueUnavailable = "TASK_MODEL_CATALOGUE_UNAVAILABLE"
const catalogueConfigUnavailable = "TASK_MODEL_CONFIG_UNAVAILABLE"

type CatalogueFailure struct{ Code string }

func (f *CatalogueFailure) Error() string { return f.Code }
