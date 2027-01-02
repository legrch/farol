//go:build darwin || linux

package daemon

import (
	"context"
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// Projects are all projects with their roots. A list that is not one, does not
// end or is asked for twice is refused.
func (c *connection) Projects(ctx context.Context) ([]codex.Project, error) {
	var projects []codex.Project
	var cursor any
	asked, ids := map[string]bool{}, map[string]bool{}
	for range catalogueclient.MaxPages {
		var page map[string]json.RawMessage
		if err := c.within(ctx, func() (err error) {
			page, err = c.ask("project/list", map[string]any{
				"cursor": cursor,
				"limit":  catalogueclient.PageSize,
			})
			return err
		}); err != nil {
			return nil, err
		}
		found, following, done, ok := catalogueclient.ProjectPage(page, ids, filesystemclient.Canonical)
		if !ok {
			break
		}
		projects = append(projects, found...)
		if done {
			return projects, nil
		}
		if asked[following] {
			break
		}
		asked[following], cursor = true, following
	}
	return nil, codex.RefuseRoute(codex.ProjectCatalogue)
}
