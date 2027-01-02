package catalogue

import (
	"encoding/json"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/pkg/fields"
)

// MaxModelPages bounds the number of pages in a model list.
const MaxModelPages = 20

// MaxPages bounds a project list.
const MaxPages = 32

// PageSize bounds each list response.
const PageSize = 100

// ModelParams asks for the model list at the given cursor.
func ModelParams(cursor string) map[string]any {
	params := map[string]any{
		"limit":         PageSize,
		"includeHidden": true,
	}
	if cursor != "" {
		params["cursor"] = cursor
	}
	return params
}

// ModelPage is the one reading of a page of model/list, for the list that a
// model is chosen from and for the client that works with it. ids and names are
// those of the pages before. done says that no page follows, else following asks
// for the next one.
func ModelPage(page map[string]json.RawMessage, ids, names map[string]bool) (models []codex.RuntimeModel, following string, done bool, err error) {
	rows, ok := fields.Array(page, "data", PageSize)
	if !ok {
		return nil, "", false, domain.ErrProxyProtocol
	}
	for _, raw := range rows {
		r, err := fields.Parse(raw)
		if err != nil {
			return nil, "", false, domain.ErrProxyProtocol
		}
		id, a := fields.Text(r, "id")
		name, b := fields.Text(r, "model")
		label, d := fields.Text(r, "displayName")
		hidden, e := fields.Bool(r, "hidden")
		efforts, f := fields.Array(r, "supportedReasoningEfforts", 32)
		if !a || !b || !d || !e || !f || !fields.Token(id, 160) || !modelName(name) || len(label) > 240 || ids[id] || names[name] {
			return nil, "", false, domain.ErrProxyProtocol
		}
		for _, ch := range label {
			if ch < 32 || ch == 127 {
				return nil, "", false, domain.ErrProxyProtocol
			}
		}
		ids[id] = true
		names[name] = true
		model := codex.RuntimeModel{
			ID:          id,
			Model:       name,
			DisplayName: label,
			Hidden:      hidden,
		}
		options := map[string]bool{}
		for _, item := range efforts {
			x, err := fields.Parse(item)
			if err != nil {
				return nil, "", false, domain.ErrProxyProtocol
			}
			effort, ok := fields.Text(x, "reasoningEffort")
			if !ok || !fields.Token(effort, 40) || options[effort] {
				return nil, "", false, domain.ErrProxyProtocol
			}
			options[effort] = true
			model.SupportedEfforts = append(model.SupportedEfforts, effort)
		}
		def, hasDefault := fields.Text(r, "defaultReasoningEffort")
		if len(options) > 0 && (!hasDefault || !options[def]) {
			return nil, "", false, domain.ErrProxyProtocol
		}
		if hasDefault && !options[def] {
			return nil, "", false, domain.ErrProxyProtocol
		}
		if hasDefault {
			model.DefaultEffort = &def
		}
		// A list without the mark names no default; a mark that is no boolean
		// must not leave another row as the only one.
		if _, said := r["isDefault"]; said {
			marked, ok := fields.Bool(r, "isDefault")
			if !ok {
				return nil, "", false, domain.ErrProxyProtocol
			}
			model.Default = marked
		}
		models = append(models, model)
	}
	following, done, ok = fields.Next(page)
	if !ok {
		return nil, "", false, domain.ErrProxyProtocol
	}
	return models, following, done, nil
}

// maxRoots bounds the roots listed for one project.
const maxRoots = 100

// ProjectPage decodes project/list and rejects IDs repeated from earlier pages.
// done marks the final page. Otherwise following names the next cursor.
func ProjectPage(page map[string]json.RawMessage, ids map[string]bool, canonical func(string) bool) (projects []codex.Project, following string, done, ok bool) {
	rows, ok := fields.Array(page, "data", PageSize)
	if !ok {
		return nil, "", false, false
	}
	for _, raw := range rows {
		row, err := fields.Parse(raw)
		id, named := fields.Text(row, "id")
		roots, listed := fields.Array(row, "roots", maxRoots)
		if err != nil || !named || !codex.Identifier(id) || ids[id] || !listed {
			return nil, "", false, false
		}
		ids[id] = true
		project := codex.Project{ID: id}
		for _, raw := range roots {
			root, err := fields.Parse(raw)
			path, is := fields.Text(root, "path")
			if err != nil || !is || !canonical(path) {
				return nil, "", false, false
			}
			project.Roots = append(project.Roots, path)
		}
		projects = append(projects, project)
	}
	following, done, ok = fields.Next(page)
	return projects, following, done, ok
}

func modelName(s string) bool {
	if !fields.Token(s, 120) {
		return false
	}
	return strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_./-", r))
	}) < 0
}
