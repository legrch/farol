//go:build darwin || linux

package tunnel

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
	"github.com/legrch/farol/pkg/descriptor"
)

var errBundle = errors.New("execution resources changed")

type Bundle struct {
	directory   string
	programs    []string
	executables []tunnel.Executable
	walked      []string
	holding     []string
	observed    map[string]unix.Stat_t
	resources   int
	invalid     bool
}

// NewBundle remembers the bundle the desktop qualified before starting this engine.
// The MCP child uses the engine itself and names its directory for both paths.
func NewBundle(program string) Bundle {
	directory := filepath.Dir(program)
	contents := filepath.Dir(filepath.Dir(directory))
	if program == "" {
		return Bundle{invalid: true}
	}
	if filepath.Base(directory) != "app" || filepath.Base(filepath.Dir(directory)) != "Resources" || filepath.Base(contents) != "Contents" {
		return Bundle{}
	}
	return observeBundle(program, directory, contents)
}

func observeBundle(program, directory, contents string) Bundle {
	root := filepath.Dir(contents)
	runtimes := bundledRuntimes(contents)
	if len(runtimes) == 0 {
		return Bundle{invalid: true}
	}
	walked := []string{directory, filepath.Join(contents, "Frameworks")}
	holding := []string{root, contents, filepath.Dir(directory)}
	observed := map[string]unix.Stat_t{}
	remember := func(path string) error {
		var stat unix.Stat_t
		// The runtime has links of its own; the rest of the bundle has none.
		if unix.Lstat(path, &stat) != nil || stat.Mode&unix.S_IFMT == unix.S_IFLNK && !strings.HasPrefix(path, walked[1]+"/") {
			return errBundle
		}
		observed[path] = stat
		return nil
	}
	// A rename can replace a bundle under the same name. The change time also
	// catches an in-place write whose modification time was restored.
	if each(walked, remember) != nil {
		return Bundle{invalid: true}
	}
	resources := len(observed)
	for _, path := range holding {
		if remember(path) != nil {
			return Bundle{invalid: true}
		}
	}
	programs := append([]string{program}, runtimes...)
	executables := make([]tunnel.Executable, 0, len(programs))
	for _, path := range programs {
		found, err := (Programs{}).Named(path)
		if err != nil || found.Path != path {
			return Bundle{invalid: true}
		}
		executables = append(executables, *found)
	}
	return Bundle{
		directory:   directory,
		programs:    programs,
		executables: executables,
		walked:      walked,
		holding:     holding,
		observed:    observed,
		resources:   resources,
	}
}

func (b Bundle) Verify(ctx context.Context, p clientport.VerifyBundleParams) error {
	if b.invalid {
		return errBundle
	}
	if b.directory == "" {
		return nil
	}
	if p.Directory != b.directory || !slices.Contains(b.programs, p.Executable) {
		return errBundle
	}
	for _, known := range b.executables {
		if ctx.Err() != nil || executable.Verify(known) != nil {
			return errBundle
		}
	}
	check := func(path string) error {
		before, known := b.observed[path]
		var after unix.Stat_t
		if !known || ctx.Err() != nil || unix.Lstat(path, &after) != nil || !unchanged(before, after) {
			return errBundle
		}
		return nil
	}
	// Directory timestamps can move without a change of resources. Compare
	// every name as well as its identity, including empty directories.
	seen := 0
	err := each(b.walked, func(path string) error {
		seen++
		return check(path)
	})
	if err != nil || seen != b.resources {
		return errBundle
	}
	for _, path := range b.holding {
		if check(path) != nil {
			return errBundle
		}
	}
	return nil
}

// each visits every name of the trees and follows no link.
func each(trees []string, visit func(string) error) error {
	for _, tree := range trees {
		err := filepath.WalkDir(tree, func(path string, _ os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			return visit(path)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// bundledRuntimes names every Electron of the bundle. A development build runs
// under the app of its own name, beside the one a release has.
func bundledRuntimes(contents string) []string {
	frameworks := filepath.Join(contents, "Frameworks")
	entries, err := os.ReadDir(frameworks)
	if err != nil {
		return nil
	}
	var runtimes []string
	for _, entry := range entries {
		path := filepath.Join(frameworks, entry.Name(), "Contents", "MacOS", "Electron")
		if !entry.IsDir() || filepath.Ext(entry.Name()) != ".app" {
			continue
		}
		if _, err := os.Lstat(path); err == nil {
			runtimes = append(runtimes, path)
		}
	}
	return runtimes
}

// unchanged asks a folder only for its identity and its mode: macOS itself marks
// the folder of an app that is opened, which moves its change time. What lies in
// it is asked file by file.
func unchanged(before, after unix.Stat_t) bool {
	if before.Mode&unix.S_IFMT != unix.S_IFDIR {
		return executable.SameFile(before, after)
	}
	return descriptor.Same(before, after) && before.Mode == after.Mode &&
		before.Uid == after.Uid && before.Gid == after.Gid
}
