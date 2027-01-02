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
		c.target(map[string]any{
			"workspaceId":  c.folder,
			"relativePath": relative,
			"pattern":      "needle",
		}), ""))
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

// A named folder whose contents a rule excludes wholesale is searched too:
// narrower rules still apply in it, and in a folder that is not excluded a rule
// for every name stays with its exceptions, as a list of what to search.
func TestASearchOfAFolderWhoseContentsAreExcludedSearchesThem(t *testing.T) {
	t.Parallel()
	fx, _, c, _ := writing(t)
	fx.write(t, "workspace/.gitignore", "dist/*\n!dist/.gitkeep\nbuild/**\n**/gen/**/*\nout/\n*.log\n")
	// What Python writes into a virtual environment.
	fx.write(t, "workspace/.venv/.gitignore", "# Created by venv\n*\n")
	fx.write(t, "workspace/out/.gitignore", "*\n!*.txt\n")
	fx.write(t, "workspace/only/.gitignore", "*\n!.gitignore\n!*.go\n")
	fx.write(t, "workspace/all/.gitignore", "*\n!*/\n!*.go\n")
	for _, file := range []string{
		".venv/pyvenv.cfg", ".venv/lib/site/a.py",
		"dist/a.js", "dist/sub/b.js", "dist/debug.log",
		"build/a.js", "build/sub/b.js",
		"src/gen/a.js", "src/gen/deep/b.js",
		"out/a.bin", "out/a.txt",
		"only/a.go", "only/b.md",
		"all/sub/a.go", "all/sub/b.md",
	} {
		fx.write(t, "workspace/"+file, "needle\n")
	}
	for _, row := range []struct {
		relative string
		want     []string
	}{
		{".", []string{"all/sub/a.go", "only/a.go"}},
		{".venv", []string{".venv/lib/site/a.py", ".venv/pyvenv.cfg"}},
		{".venv/lib", []string{".venv/lib/site/a.py"}},
		{"dist", []string{"dist/a.js", "dist/sub/b.js"}},
		{"dist/sub", []string{"dist/sub/b.js"}},
		{"build", []string{"build/a.js", "build/sub/b.js"}},
		{"src/gen", []string{"src/gen/a.js", "src/gen/deep/b.js"}},
		{"out", []string{"out/a.bin", "out/a.txt"}},
		{"only", []string{"only/a.go"}},
		{"all", []string{"all/sub/a.go"}},
		{"all/sub", []string{"all/sub/a.go"}},
	} {
		if got := found(t, c, row.relative); !slices.Equal(got, row.want) {
			t.Errorf("%s: %v, want %v", row.relative, got, row.want)
		}
	}
}
