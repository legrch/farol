package codex

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
	"github.com/legrch/farol/pkg/fields"
)

func (c *Client) catalogue(ctx context.Context) error {
	cursor := ""
	seenCursor := map[string]bool{}
	ids := map[string]bool{}
	names := map[string]bool{}
	found := false
	for page := 0; page < catalogueclient.MaxModelPages; page++ {
		m, err := c.rpc(ctx, "model/list", catalogueclient.ModelParams(cursor))
		if err != nil {
			return err
		}
		models, n, done, err := catalogueclient.ModelPage(m, ids, names)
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
			return domain.ErrProxyProtocol
		}
		seenCursor[n] = true
		cursor = n
	}
	return domain.ErrProxyProtocol
}

func (c *Client) project(ctx context.Context) error {
	var cursor any
	seen := map[string]bool{}
	matches := 0
	matched := false
	ids := map[string]bool{}
	for page := 0; page < catalogueclient.MaxPages; page++ {
		m, err := c.rpc(ctx, "project/list", map[string]any{
			"cursor": cursor,
			"limit":  catalogueclient.PageSize,
		})
		if err != nil {
			return err
		}
		found, n, done, ok := catalogueclient.ProjectPage(m, ids, filesystemclient.Canonical)
		if !ok {
			return domain.ErrProxyProtocol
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
			return domain.ErrProxyProtocol
		}
		seen[n] = true
		cursor = n
	}
	return domain.ErrProxyProtocol
}

func turnLifecycle(m map[string]json.RawMessage) (task.Lifecycle, bool) {
	s, ok := fields.Text(m, "status")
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
