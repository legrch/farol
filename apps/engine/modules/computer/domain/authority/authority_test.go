package authority

import (
	"fmt"
	"testing"
)

func TestExclusionBudgetAndRootScopedApproval(t *testing.T) {
	a, n, _ := fixtures(t)
	a.Workspaces[0].Root = "/"
	n.Workspaces[0].Root = "/"
	n.Workspaces[0].Mode = Exact
	n.Workspaces[0].Paths = []string{"/readme"}
	if _, err := Derive(a, n, now); err != nil {
		t.Fatal(err)
	}
	a, n, _ = fixtures(t)
	for i := 0; i < 20; i++ {
		a.ExcludedPaths = append(a.ExcludedPaths, Exclusion{
			WorkspaceID: "work",
			Path:        fmt.Sprintf("/work/approval%d", i),
		})
		n.ExcludedPaths = append(n.ExcludedPaths, Exclusion{
			WorkspaceID: "work",
			Path:        fmt.Sprintf("/work/task%d", i),
		})
	}
	_, err := Derive(a, n, now)
	failure(t, err, "AUTHORITY_INFLATION_DENIED", "task-admission")
}
