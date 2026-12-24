//go:build darwin || linux

package engine

import (
	"encoding/json"
	"slices"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// found is the files a search for "needle" below relative matched.
func found(t *testing.T, c *connector, relative string) []string {
	t.Helper()
	response := data[wire.ComputerSearchResponse](t, "ComputerSearchResponse", c.ok("computer.workspace.search",
		c.target(map[string]any{"workspaceId": c.folder, "relativePath": relative, "pattern": "needle"}), ""))
	var matches []wire.ComputerSearchMatch
	must(t, json.Unmarshal(response.Matches, &matches))
	paths := []string{}
	for _, match := range matches {
		paths = append(paths, match.Path)
	}
	slices.Sort(paths)
	return paths
}

// A folder search leaves out what .gitignore excludes. A folder that is named
// is searched whole, although it or a folder above it is excluded, and with
// either spelling of the rule.
func TestASearchOfAnExcludedFolderSearchesWhatIsInIt(t *testing.T) {
	t.Parallel()
	fx, _, c, _ := writing(t)
	fx.write(t, "workspace/.gitignore", "node_modules\nbuild/\n*.log\n!keep.log\n/top\n")
	for _, file := range []string{
		"src/a.js", "src/node_modules/x.js", "src/top/kept.js",
		"node_modules/pkg/index.js", "node_modules/pkg/lib/deep.js", "node_modules/pkg/debug.log",
		"build/out/a.js", "build/out/more/b.js",
		"trace.log", "keep.log", "top/x.js",
	} {
		fx.write(t, "workspace/"+file, "needle\n")
	}
	for _, row := range []struct {
		relative string
		want     []string
	}{
		{".", []string{"keep.log", "src/a.js", "src/top/kept.js"}},
		{"node_modules/pkg", []string{"node_modules/pkg/index.js", "node_modules/pkg/lib/deep.js"}},
		{"node_modules", []string{"node_modules/pkg/index.js", "node_modules/pkg/lib/deep.js"}},
		{"build/out", []string{"build/out/a.js", "build/out/more/b.js"}},
		{"build", []string{"build/out/a.js", "build/out/more/b.js"}},
		{"node_modules/pkg/debug.log", []string{"node_modules/pkg/debug.log"}},
	} {
		if got := found(t, c, row.relative); !slices.Equal(got, row.want) {
			t.Errorf("%s: %v, want %v", row.relative, got, row.want)
		}
	}
}
