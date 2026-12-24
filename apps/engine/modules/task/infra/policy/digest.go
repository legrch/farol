package policy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"sort"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
)

type SHA256Digester struct{}

func (SHA256Digester) Digest(p client.TaskModelPolicy) (string, error) {
	canonical, err := canonicalPolicy(p)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(canonical)
	return hex.EncodeToString(sum[:]), nil
}

// Restricted ASCII strings make these array bytes identical to JSON.stringify.
// Missing defaultEffort is null; harness names and aliases are sorted.
func canonicalPolicy(p client.TaskModelPolicy) ([]byte, error) {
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
