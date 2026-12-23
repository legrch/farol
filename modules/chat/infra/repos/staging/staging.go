// Package staging keeps the private copies of the files an attachment task is
// sent from, under one directory of the profile's state directory and one
// directory per operation: the same names, modes, limits and checks that every
// build so far has used. No failure names a file.
package staging

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/modules/chat/domain/operation"
	"github.com/legrch/farol/modules/chat/domain/task"
)

const directory = "attachment-staging"

// ErrDirectory refuses a state directory that would depend on where the process
// runs.
var ErrDirectory = errors.New("attachment staging directory is not a clean absolute path")

// Repository is the staging of one state directory. It holds nothing between
// calls; constructing it touches nothing.
type Repository struct{ root string }

// New is inert: it touches nothing.
func New(state string) (*Repository, error) {
	if !filepath.IsAbs(state) || filepath.Clean(state) != state {
		return nil, ErrDirectory
	}
	return &Repository{root: filepath.Join(state, directory)}, nil
}

// Stage copies the selected files into the operation's own new directory. On a
// failure nothing of the operation stays, or the failure is task.ErrLeftover.
func (r *Repository) Stage(ctx context.Context, id string, paths []string) (files []task.File, err error) {
	if !operation.Identifier(id) {
		return nil, task.ErrStaging
	}
	if err := task.Selection(paths); err != nil {
		return nil, err
	}
	if err := r.private(); err != nil {
		return nil, err
	}
	own := filepath.Join(r.root, id)
	if os.Mkdir(own, 0o700) != nil {
		return nil, task.ErrStaging
	}
	defer func() {
		if err != nil {
			files = nil
			if os.RemoveAll(own) != nil {
				err = task.ErrLeftover
			}
		}
	}()
	names, total := map[string]bool{}, int64(0)
	for _, source := range paths {
		if ctx.Err() != nil {
			return nil, task.ErrStaging
		}
		name, data, err := selected(source)
		if err != nil {
			return nil, err
		}
		kind, err := task.MIME(name, data)
		if err != nil {
			return nil, err
		}
		if names[name] {
			return nil, task.ErrSelection
		}
		names[name] = true
		if total += int64(len(data)); total > task.MaxTotalBytes {
			return nil, task.ErrSize
		}
		target := filepath.Join(own, name)
		if write(target, data) != nil {
			return nil, task.ErrStaging
		}
		files = append(files, task.File{Name: name, MIME: kind, Bytes: int64(len(data)), SHA256: digest(data), Path: target})
	}
	return files, nil
}

// Verify reads the copies again, as the page is about to be given them.
func (r *Repository) Verify(ctx context.Context, files []task.File) error {
	for _, file := range files {
		if ctx.Err() != nil {
			return task.ErrStaging
		}
		if err := verify(file); err != nil {
			return err
		}
	}
	return nil
}

// Remove deletes the copies of one operation. A root that was never made holds
// none.
func (r *Repository) Remove(_ context.Context, id string) error {
	if !operation.Identifier(id) {
		return task.ErrStaging
	}
	if there, err := r.present(); err != nil || !there {
		return err
	}
	if os.RemoveAll(filepath.Join(r.root, id)) != nil {
		return task.ErrStaging
	}
	return nil
}

// Sweep deletes the directory of every operation and nothing else.
func (r *Repository) Sweep(context.Context) error {
	if there, err := r.present(); err != nil || !there {
		return err
	}
	entries, err := os.ReadDir(r.root)
	if err != nil {
		return task.ErrStaging
	}
	for _, entry := range entries {
		// Every one is tried: one that stays does not keep the others.
		if operation.Identifier(entry.Name()) && os.RemoveAll(filepath.Join(r.root, entry.Name())) != nil {
			err = task.ErrStaging
		}
	}
	return err
}

// present reports that the root is there, and refuses one that is no directory
// of this user.
func (r *Repository) present() (bool, error) {
	info, err := os.Lstat(r.root)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil || !info.IsDir() || !owned(info):
		return false, task.ErrStaging
	}
	return true, nil
}

// private makes the root and takes back the access of others.
func (r *Repository) private() error {
	if os.MkdirAll(r.root, 0o700) != nil {
		return task.ErrStaging
	}
	info, err := os.Lstat(r.root)
	if err != nil || !info.IsDir() || !owned(info) {
		return task.ErrStaging
	}
	if info.Mode().Perm()&0o077 != 0 && os.Chmod(r.root, 0o700) != nil {
		return task.ErrStaging
	}
	return nil
}

// selected reads one file the owner picked: a plain file of this user with one
// name, within the limit and unchanged while it is read.
func selected(source string) (name string, data []byte, err error) {
	if !filepath.IsAbs(source) || strings.ContainsRune(source, 0) {
		return "", nil, task.ErrSelection
	}
	name = filepath.Base(source)
	// A name that is not text could not be told to the desktop as it is.
	if name == "." || name == ".." || name == string(filepath.Separator) || !utf8.ValidString(name) {
		return "", nil, task.ErrSelection
	}
	file, err := open(source)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, task.ErrMissing
	}
	if err != nil {
		return "", nil, task.ErrSelection
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", nil, task.ErrStaging
	}
	switch {
	case !single(info):
		return "", nil, task.ErrSelection
	case info.Size() <= 0:
		return "", nil, task.ErrSelection
	case info.Size() > task.MaxFileBytes:
		return "", nil, task.ErrSize
	}
	data, err = io.ReadAll(io.LimitReader(file, info.Size()+1))
	if err != nil || int64(len(data)) != info.Size() {
		return "", nil, task.ErrStaging
	}
	return name, data, nil
}

func write(target string, data []byte) (err error) {
	file, err := create(target)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if _, err := file.Write(data); err != nil {
		return err
	}
	return file.Sync()
}

func verify(held task.File) error {
	file, err := open(held.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return task.ErrMissing
	}
	if err != nil {
		return task.ErrStaging
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !single(info) || info.Mode().Perm()&0o077 != 0 {
		return task.ErrStaging
	}
	if info.Size() != held.Bytes {
		return task.ErrMissing
	}
	data, err := io.ReadAll(io.LimitReader(file, held.Bytes+1))
	if err != nil {
		return task.ErrStaging
	}
	if int64(len(data)) != held.Bytes || digest(data) != held.SHA256 {
		return task.ErrMissing
	}
	return nil
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
