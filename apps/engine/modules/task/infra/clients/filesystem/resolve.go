//go:build unix

package filesystem

import (
	"errors"
	"path/filepath"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// Resolve follows every link of the name and spells the file as the platform
// stores it, which is what the probe compares with.
func (Client) Resolve(name string) *clientport.ResolveResult {
	var target unix.Stat_t
	if err := unix.Stat(name, &target); errors.Is(err, unix.ELOOP) {
		return &clientport.ResolveResult{
			Path:    "",
			Refusal: codex.SymlinkLoop,
		}
	}
	resolved, err := filepath.EvalSymlinks(name)
	if err != nil || !filepath.IsAbs(resolved) {
		return &clientport.ResolveResult{
			Path:    "",
			Refusal: codex.Unreadable,
		}
	}
	canonical, err := stored(resolved)
	if err != nil {
		return &clientport.ResolveResult{
			Path:    "",
			Refusal: codex.Unreadable,
		}
	}
	return &clientport.ResolveResult{
		Path:    canonical,
		Refusal: "",
	}
}
