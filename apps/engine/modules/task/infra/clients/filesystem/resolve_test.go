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
	if resolved := files.Resolve(good); resolved.Path != file || resolved.Refusal != "" {
		t.Fatal(resolved.Path, resolved.Refusal)
	}
	if resolved := files.Resolve(dangling); resolved.Path != "" || resolved.Refusal != codex.Unreadable {
		t.Fatal(resolved.Path, resolved.Refusal)
	}
	if resolved := files.Resolve(loop); resolved.Path != "" || resolved.Refusal != codex.SymlinkLoop {
		t.Fatal(resolved.Path, resolved.Refusal)
	}
}
