package codex

import (
	"encoding/json"

	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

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
