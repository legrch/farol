package image

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Each change is seen by a copy that passed before it: nothing is remembered
// over a later use.
func TestAChangedCopyIsSeenAtTheNextUse(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, app string){
		"a byte": func(t *testing.T, app string) {
			must(t, os.WriteFile(filepath.Join(app, "Contents/Resources/app/computer-mcp.cjs"), []byte("// another\n"), 0o644))
		},
		"a mode": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Join(app, "Contents/Resources/nothing"), 0o640))
		},
		"an entry": func(t *testing.T, app string) { dir(t, filepath.Join(app, "Contents/Resources/added"), 0o700) },
		"a link": func(t *testing.T, app string) {
			link := filepath.Join(app, "Contents/Resources/current")
			must(t, os.Remove(link))
			must(t, os.Symlink("shared", link))
		},
		"a link out of the copy": func(t *testing.T, app string) {
			must(t, os.Symlink("../../../..", filepath.Join(app, "Contents/out")))
		},
		"an app others can enter": func(t *testing.T, app string) { must(t, os.Chmod(app, 0o755)) },
		"a capture others can enter": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Dir(app), 0o750))
		},
		"captures others can enter": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Dir(filepath.Dir(app)), 0o701))
		},
		"a parent others can write": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Dir(filepath.Dir(filepath.Dir(app))), 0o720))
		},
		"an ancestor others can write": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(app)))), 0o777))
		},
		"an executable with a second name": func(t *testing.T, app string) {
			must(t, os.Link(filepath.Join(app, "Contents/MacOS/Sample"), filepath.Join(filepath.Dir(app), "second")))
		},
		"an executable others can write": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Join(app, "Contents/MacOS/Sample"), 0o775))
		},
		"a file that cannot be run": func(t *testing.T, app string) {
			must(t, os.Chmod(filepath.Join(app, "Contents/MacOS/Sample"), 0o644))
		},
		"the same bytes in another executable": func(t *testing.T, app string) {
			path := filepath.Join(app, "Contents/MacOS/Sample")
			raw, err := os.ReadFile(path)
			must(t, err)
			must(t, os.Rename(path, filepath.Join(filepath.Dir(app), "old")))
			must(t, os.WriteFile(path, raw, 0o700))
			must(t, os.Chmod(path, 0o755))
		},
		"an app reached through a link": func(t *testing.T, app string) {
			moved := filepath.Join(filepath.Dir(app), "moved")
			must(t, os.Rename(app, moved))
			must(t, os.Symlink(moved, app))
		},
	} {
		t.Run(name, func(t *testing.T) {
			told := captured(t)
			owner := New(release())
			must(t, owner.Recheck(context.Background(), told))
			change(t, app(told))
			unconfirmed(t, owner.Recheck(context.Background(), told))
		})
	}
}
