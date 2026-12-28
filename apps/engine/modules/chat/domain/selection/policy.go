package selection

import (
	"encoding/json"
	"sort"
)

// TaskPolicy is a value mapping of the existing settings.tasks, as its identity
// binds it. Composition parses the strict configuration boundary before mapping
// it here; the application validates names, bounds and default memberships.
type TaskPolicy struct {
	DefaultHarness string
	Harnesses      map[string]TaskHarness
}

type TaskHarness struct {
	DefaultModel string
	Models       map[string]TaskModel
}

type TaskModel struct {
	Model         string
	DefaultEffort *string
}

// CanonicalTaskPolicy is the taskPolicyIdentity form shared with TypeScript:
// nested arrays with harnesses and aliases sorted. All policy strings are
// restricted ASCII, so json.Marshal has the same string bytes as JSON.stringify
// (no HTML escaping or Unicode sorting differences). Empty arrays must be [] and
// an absent default effort must be null, never omitted.
func CanonicalTaskPolicy(p TaskPolicy) ([]byte, error) {
	names := make([]string, 0, len(p.Harnesses))
	for name := range p.Harnesses {
		names = append(names, name)
	}
	sort.Strings(names)
	harnesses := make([]any, 0, len(names))
	for _, name := range names {
		h := p.Harnesses[name]
		aliases := make([]string, 0, len(h.Models))
		for alias := range h.Models {
			aliases = append(aliases, alias)
		}
		sort.Strings(aliases)
		models := make([]any, 0, len(aliases))
		for _, alias := range aliases {
			m := h.Models[alias]
			models = append(models, []any{alias, m.Model, m.DefaultEffort})
		}
		harnesses = append(harnesses, []any{name, h.DefaultModel, models})
	}
	return json.Marshal([]any{"farol-task-policy/1", p.DefaultHarness, harnesses})
}
