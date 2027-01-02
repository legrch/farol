//go:build unix

package filesystem

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

func TestResolveFollowsLinksAndNamesWhyItCannot(t *testing.T) {
	root, file := scratch(t)
	good, dangling, loop := filepath.Join(root, "good"), filepath.Join(root, "dangling"), filepath.Join(root, "loop")
	for link, target := range map[string]string{
		good:     file,
		dangling: filepath.Join(root, "missing"),
		loop:     loop,
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	var files Client
	if got, refusal := files.Resolve(good); got != file || refusal != "" {
		t.Fatal(got, refusal)
	}
	if got, refusal := files.Resolve(dangling); got != "" || refusal != codex.Unreadable {
		t.Fatal(got, refusal)
	}
	if got, refusal := files.Resolve(loop); got != "" || refusal != codex.SymlinkLoop {
		t.Fatal(got, refusal)
	}
}
