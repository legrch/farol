package codex

import (
	"context"
	"encoding/json"

	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func (c *Client) catalogue(ctx context.Context) error {
	cursor := ""
	seenCursor := map[string]bool{}
	ids := map[string]bool{}
	names := map[string]bool{}
	found := false
	for page := 0; page < 20; page++ {
		params := map[string]any{"limit": pageSize, "includeHidden": true}
		if cursor != "" {
			params["cursor"] = cursor
		}
		m, err := c.rpc(ctx, "model/list", params)
		if err != nil {
			return err
		}
		rows, ok := array(m, "data", pageSize)
		if !ok {
			return protocolError()
		}
		for _, raw := range rows {
			r, err := parse(raw)
			if err != nil {
				return err
			}
			id, a := str(r, "id")
			name, b := str(r, "model")
			label, d := str(r, "displayName")
			_, e := boolean(r, "hidden")
			efforts, f := array(r, "supportedReasoningEfforts", 32)
			if !a || !b || !d || !e || !f || !token(id, 160) || !modelName(name) || len(label) > 240 || ids[id] || names[name] {
				return protocolError()
			}
			for _, ch := range label {
				if ch < 32 || ch == 127 {
					return protocolError()
				}
			}
			ids[id] = true
			names[name] = true
			options := map[string]bool{}
			for _, item := range efforts {
				x, err := parse(item)
				if err != nil {
					return err
				}
				effort, ok := str(x, "reasoningEffort")
				if !ok || !token(effort, 40) || options[effort] {
					return protocolError()
				}
				options[effort] = true
			}
			def, hasDefault := str(r, "defaultReasoningEffort")
			if len(options) > 0 && (!hasDefault || !options[def]) {
				return protocolError()
			}
			if hasDefault && !options[def] {
				return protocolError()
			}
			if name == c.selection.Binding.Model {
				// The resolved binding must already contain its effective effort.
				// Never mutate the binding by resolving a default inside the client.
				if c.selection.Binding.Effort == "" && len(options) > 0 || c.selection.Binding.Effort != "" && !options[c.selection.Binding.Effort] {
					return task.ErrUnsupported
				}
				found = true
			}
		}
		n, done, ok := next(m)
		if !ok {
			return protocolError()
		}
		if done {
			if found {
				return nil
			}
			return task.ErrUnsupported
		}
		if seenCursor[n] {
			return protocolError()
		}
		seenCursor[n] = true
		cursor = n
	}
	return protocolError()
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
			return task.ErrIdentity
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
func projectPage(page map[string]json.RawMessage, ids map[string]bool) (projects []domain.Project, following string, done, ok bool) {
	rows, ok := array(page, "data", pageSize)
	if !ok {
		return nil, "", false, false
	}
	for _, raw := range rows {
		row, err := parse(raw)
		id, named := str(row, "id")
		roots, listed := array(row, "roots", maxRoots)
		if err != nil || !named || !providerID(id) || ids[id] || !listed {
			return nil, "", false, false
		}
		ids[id] = true
		project := domain.Project{ID: id}
		for _, raw := range roots {
			root, err := parse(raw)
			path, is := str(root, "path")
			if err != nil || !is || !canonical(path) {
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
