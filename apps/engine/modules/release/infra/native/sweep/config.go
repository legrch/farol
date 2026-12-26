//go:build darwin || linux

package sweep

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
	deliveryrepo "github.com/legrch/farol/apps/engine/modules/release/infra/repos/delivery"
	"github.com/legrch/farol/pkg/limit"
)

const (
	state     = "farol-state"
	connector = "secure-mcp-connector"

	configurationFiles = 200
	configurationBytes = 1 << 20
)

var errConfiguration = errors.New("the saved configuration cannot be read")

// unfinished are the records in the folder of updates that say an update, a restore
// or a download is not over; replacement is one in the state of the desktop.
func unfinished() []string {
	return []string{"restore-pending.json", "download-pending.json", "package-cleanup-pending.json"}
}

const (
	replacement = "installed-replacement.pending"
	ready       = "ready.json"
)

// Resting asks for each of those records.
func (r *root) Resting() (bool, error) {
	at := int(r.folder.Fd())
	for _, name := range unfinished() {
		if !r.absent(at, name) {
			return false, nil
		}
	}
	if !r.absent(unix.AT_FDCWD, filepath.Join(r.profile(), state, replacement)) {
		return false, nil
	}
	data, _, err := deliveryrepo.Read(at, ready)
	if err != nil {
		return false, err
	}
	if data == nil {
		return true, nil
	}
	retained, err := codec.DecodeRetained(data)
	if err != nil {
		return false, err
	}
	return retained.Operation == nil && retained.Preparation == nil, nil
}

func (r *root) absent(at int, name string) bool {
	_, _, _, err := r.system.entry(at, name)
	return errors.Is(err, unix.ENOENT)
}

// Configuration reads the settings of the desktop, the profiles of its connector,
// which are below the state, and the configuration of Codex. A folder that should
// be there and is not says that the looking is wrong, not that nothing names an
// image.
func (r *root) Configuration(ctx context.Context, codex string) (string, error) {
	folder := filepath.Join(r.profile(), state)
	if _, mode, uid, err := r.system.entry(unix.AT_FDCWD, folder); err != nil || !foldered(mode, uid, others) {
		return "", errConfiguration
	}
	settings, root := filepath.Join(folder, "config.json"), filepath.Join(folder, connector)
	profiles := filepath.Join(root, "profiles")
	if missing(settings) || !leads(root) || !leads(filepath.Dir(codex)) {
		return "", errConfiguration
	}
	if missing(profiles) {
		// The connector makes these after its profiles.
		for _, mark := range []string{"state", "runtime", "client.lock"} {
			if !missing(filepath.Join(root, mark)) {
				return "", errConfiguration
			}
		}
	}
	// Often a link into the user's own files.
	if real, err := filepath.EvalSymlinks(codex); err == nil {
		codex = real
	} else if !missing(codex) {
		return "", errConfiguration
	}
	read := reader{ctx: ctx}
	for _, name := range []string{profiles, settings, codex} {
		if err := read.add(name); err != nil {
			return "", errors.Join(errConfiguration, err)
		}
	}
	return read.text.String(), nil
}

// missing is whether certainly nothing has the name.
func missing(name string) bool {
	_, err := os.Lstat(name)
	return errors.Is(err, fs.ErrNotExist)
}

// leads is false for a link that leads nowhere: what lies behind it cannot be told
// from nothing.
func leads(name string) bool {
	if missing(name) {
		return true
	}
	_, err := filepath.EvalSymlinks(name)
	return err == nil
}

// reader collects the text of files and of all files in folders.
type reader struct {
	ctx   context.Context
	text  strings.Builder
	files int
}

func (r *reader) add(name string) error {
	if err := r.ctx.Err(); err != nil {
		return err
	}
	file, err := os.OpenFile(name, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	// It was only read.
	defer func() { _ = file.Close() }()
	if r.files++; r.files > configurationFiles {
		return limit.ErrTooLarge
	}
	is, err := file.Stat()
	switch {
	case err != nil:
		return err
	case is.IsDir():
		names, err := file.Readdirnames(-1)
		for _, one := range names {
			err = errors.Join(err, r.add(filepath.Join(name, one)))
		}
		return err
	case !is.Mode().IsRegular():
		return errConfiguration
	}
	data, err := limit.Read(file, configurationBytes)
	r.text.Write(data)
	r.text.WriteByte('\n')
	return err
}
