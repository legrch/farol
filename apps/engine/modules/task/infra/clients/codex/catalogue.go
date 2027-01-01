package codex

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// The most pages one model list may take.
const maxModelPages = 20

func (c *Client) catalogue(ctx context.Context) error {
	cursor := ""
	seenCursor := map[string]bool{}
	ids := map[string]bool{}
	names := map[string]bool{}
	found := false
	for page := 0; page < maxModelPages; page++ {
		m, err := c.rpc(ctx, "model/list", modelParams(cursor))
		if err != nil {
			return err
		}
		models, n, done, err := modelPage(m, ids, names)
		if err != nil {
			return err
		}
		for _, model := range models {
			if model.Model == c.selection.Binding.Model {
				// The resolved binding must already contain its effective effort.
				// Never mutate the binding by resolving a default inside the client.
				if c.selection.Binding.Effort == "" && len(model.SupportedEfforts) > 0 || c.selection.Binding.Effort != "" && !slices.Contains(model.SupportedEfforts, c.selection.Binding.Effort) {
					return domain.ErrUnsupported
				}
				found = true
			}
		}
		if done {
			if found {
				return nil
			}
			return domain.ErrUnsupported
		}
		if seenCursor[n] {
			return protocolError()
		}
		seenCursor[n] = true
		cursor = n
	}
	return protocolError()
}

func modelParams(cursor string) map[string]any {
	params := map[string]any{"limit": pageSize, "includeHidden": true}
	if cursor != "" {
		params["cursor"] = cursor
	}
	return params
}

// modelPage is the one reading of a page of model/list, for the list that a
// model is chosen from and for the client that works with it. ids and names are
// those of the pages before. done says that no page follows, else following asks
// for the next one.
func modelPage(page map[string]json.RawMessage, ids, names map[string]bool) (models []codex.RuntimeModel, following string, done bool, err error) {
	rows, ok := array(page, "data", pageSize)
	if !ok {
		return nil, "", false, protocolError()
	}
	for _, raw := range rows {
		r, err := parse(raw)
		if err != nil {
			return nil, "", false, err
		}
		id, a := str(r, "id")
		name, b := str(r, "model")
		label, d := str(r, "displayName")
		hidden, e := boolean(r, "hidden")
		efforts, f := array(r, "supportedReasoningEfforts", 32)
		if !a || !b || !d || !e || !f || !token(id, 160) || !modelName(name) || len(label) > 240 || ids[id] || names[name] {
			return nil, "", false, protocolError()
		}
		for _, ch := range label {
			if ch < 32 || ch == 127 {
				return nil, "", false, protocolError()
			}
		}
		ids[id] = true
		names[name] = true
		model := codex.RuntimeModel{ID: id, Model: name, DisplayName: label, Hidden: hidden}
		options := map[string]bool{}
		for _, item := range efforts {
			x, err := parse(item)
			if err != nil {
				return nil, "", false, err
			}
			effort, ok := str(x, "reasoningEffort")
			if !ok || !token(effort, 40) || options[effort] {
				return nil, "", false, protocolError()
			}
			options[effort] = true
			model.SupportedEfforts = append(model.SupportedEfforts, effort)
		}
		def, hasDefault := str(r, "defaultReasoningEffort")
		if len(options) > 0 && (!hasDefault || !options[def]) {
			return nil, "", false, protocolError()
		}
		if hasDefault && !options[def] {
			return nil, "", false, protocolError()
		}
		if hasDefault {
			model.DefaultEffort = &def
		}
		// A list without the mark names no default; a mark that is no boolean
		// must not leave another row as the only one.
		if _, said := r["isDefault"]; said {
			marked, ok := boolean(r, "isDefault")
			if !ok {
				return nil, "", false, protocolError()
			}
			model.Default = marked
		}
		models = append(models, model)
	}
	following, done, ok = next(page)
	if !ok {
		return nil, "", false, protocolError()
	}
	return models, following, done, nil
}

func (c *Client) project(ctx context.Context) error {
	var cursor any
	seen := map[string]bool{}
	matches := 0
	matched := false
	ids := map[string]bool{}
	for page := 0; page < maxPages; page++ {
		m, err := c.rpc(ctx, "project/list", map[string]any{"cursor": cursor, "limit": pageSize})
		if err != nil {
			return err
		}
		found, n, done, ok := projectPage(m, ids)
		if !ok {
			return protocolError()
		}
		for _, project := range found {
			for _, root := range project.Roots {
				if root == c.selection.Binding.Project.Path {
					matches++
					matched = project.ID == c.selection.Binding.ProjectID
				}
			}
		}
		if done {
			if matches == 1 && matched {
				return nil
			}
			return domain.ErrIdentity
		}
		if seen[n] {
			return protocolError()
		}
		seen[n] = true
		cursor = n
	}
	return protocolError()
}

// The most roots one project may list.
const maxRoots = 100

// projectPage is the one reading of a page of project/list, for the approval of
// a route and for the client that works over it: a route is approved only over
// pages that the client will read. ids are those of the pages before. done says
// that no page follows, else following asks for the next one.
func projectPage(page map[string]json.RawMessage, ids map[string]bool) (projects []codex.Project, following string, done, ok bool) {
	rows, ok := array(page, "data", pageSize)
	if !ok {
		return nil, "", false, false
	}
	for _, raw := range rows {
		row, err := parse(raw)
		id, named := str(row, "id")
		roots, listed := array(row, "roots", maxRoots)
		if err != nil || !named || !codex.Identifier(id) || ids[id] || !listed {
			return nil, "", false, false
		}
		ids[id] = true
		project := codex.Project{ID: id}
		for _, raw := range roots {
			root, err := parse(raw)
			path, is := str(root, "path")
			if err != nil || !is || !filesystem.Canonical(path) {
				return nil, "", false, false
			}
			project.Roots = append(project.Roots, path)
		}
		projects = append(projects, project)
	}
	following, done, ok = next(page)
	return projects, following, done, ok
}

func turnLifecycle(m map[string]json.RawMessage) (task.Lifecycle, bool) {
	s, ok := str(m, "status")
	if !ok {
		return task.Unknown, false
	}
	switch s {
	case "inProgress":
		return task.Running, true
	case "completed":
		return task.Completed, true
	case "failed":
		return task.Failed, true
	case "interrupted":
		return task.Interrupted, true
	}
	return task.Unknown, false
}
