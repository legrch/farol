package policy

import (
	"slices"
	"strings"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Policy is configured data, never proof of an executable harness,
// catalogue availability, entitlement, account access or permission.
type Policy struct {
	DefaultHarness string
	Harnesses      map[string]Harness
}

type Harness struct {
	DefaultModel string
	Models       map[string]Model
}

type Model struct {
	Model         string
	DefaultEffort *string
}

type Request struct {
	Harness *string
	Model   *string
	Effort  *string
}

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

type Resolution struct {
	Status       Status
	Selection    *Selection
	ConfigSHA256 string
}

func Supported() []string {
	return []string{string(task.Codex)}
}

func (p Policy) Valid() bool {
	if !ValidName(p.DefaultHarness) || len(p.Harnesses) < 1 || len(p.Harnesses) > 16 {
		return false
	}
	if _, ok := p.Harnesses[p.DefaultHarness]; !ok {
		return false
	}
	for name, h := range p.Harnesses {
		if !ValidName(name) || !ValidName(h.DefaultModel) || len(h.Models) < 1 || len(h.Models) > 64 {
			return false
		}
		if _, ok := h.Models[h.DefaultModel]; !ok {
			return false
		}
		for alias, m := range h.Models {
			if !ValidName(alias) || !ValidModel(m.Model) || !optional(m.DefaultEffort, ValidEffort) {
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

func ValidName(s string) bool {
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

func ValidEffort(s string) bool {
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

func ValidModel(s string) bool {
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

func (r Request) Valid() bool {
	return optional(r.Harness, ValidName) && optional(r.Model, ValidName) && optional(r.Effort, ValidEffort)
}

// Select chooses from a validated policy before the application computes its identity.
func (p Policy) Select(r Request, supported []string) Resolution {
	if !r.Valid() {
		return Resolution{Status: SelectionInvalid}
	}
	harness := fallback(r.Harness, p.DefaultHarness)
	h, ok := p.Harnesses[harness]
	if !ok {
		return Resolution{Status: HarnessMissing}
	}
	if !slices.Contains(supported, harness) {
		return Resolution{Status: HarnessUnsupported}
	}
	alias := fallback(r.Model, h.DefaultModel)
	m, ok := h.Models[alias]
	if !ok {
		return Resolution{Status: ModelMissing}
	}
	effort := r.Effort
	if effort == nil {
		effort = m.DefaultEffort
	}
	selection := &Selection{
		Harness:    strings.Clone(harness),
		ModelAlias: strings.Clone(alias),
		Model:      strings.Clone(m.Model),
		Effort:     cloneString(effort),
	}
	return Resolution{
		Status:    Ready,
		Selection: selection,
	}
}

func fallback(v *string, otherwise string) string {
	if v != nil {
		return *v
	}
	return otherwise
}

// Default selects the runtime default only when no policy was saved.
func Default(models []codex.RuntimeModel) (source.Selection, error) {
	model, err := codex.DefaultModel(models)
	if err != nil {
		return source.Selection{}, err
	}
	if !ValidModel(model.Model) || !optional(model.DefaultEffort, ValidEffort) {
		return source.Selection{}, domain.ErrAgentModel
	}
	effort := cloneString(model.DefaultEffort)
	return source.Selection{
		Harness:      "codex",
		ModelAlias:   defaultAlias,
		Model:        model.Model,
		Effort:       effort,
		ConfigSHA256: defaultDigest(model.Model, effort),
	}, nil
}

// defaultAlias names the choice that no saved policy made.
const defaultAlias = "default"

// defaultDigest stands for the policy that was not saved: the versioned model and
// effort. Neither may hold a line break.
func defaultDigest(model string, effort *string) string {
	text := "farol-task-default-model/1\n" + model + "\n"
	if effort != nil {
		text += *effort
	}
	return digest.Of([]byte(text + "\n"))
}

func cloneString(s *string) *string {
	if s == nil {
		return nil
	}
	value := strings.Clone(*s)
	return &value
}
