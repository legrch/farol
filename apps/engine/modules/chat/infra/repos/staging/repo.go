// Package staging keeps the private copies of the files an attachment task is
// sent from, under one directory of the profile's state directory and one
// directory per operation: the same names, modes, limits and checks that every
// build so far has used. No failure names a file.
package staging

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
)

const directory = "attachment-staging"

// ErrDirectory refuses a state directory that would depend on where the process
// runs.
var ErrDirectory = errors.New("attachment staging directory is not a clean absolute path")

// Repo is the staging of one state directory. It holds nothing between
// calls; constructing it touches nothing.
type Repo struct {
	root string
}

// New is inert: it touches nothing.
func New(state string) (*Repo, error) {
	if !filepath.IsAbs(state) || filepath.Clean(state) != state {
		return nil, ErrDirectory
	}
	return &Repo{root: filepath.Join(state, directory)}, nil
}

// VerifyFiles reads the copies again, as the page is about to be given them.
func (r *Repo) VerifyFiles(ctx context.Context, files []task.File) error {
	for _, file := range files {
		if ctx.Err() != nil {
			return domain.ErrAttachmentStaging
		}
		if err := verify(file); err != nil {
			return err
		}
	}
	return nil
}

// SweepFiles deletes the directory of every operation and nothing else.
func (r *Repo) SweepFiles(context.Context) error {
	if there, err := r.present(); err != nil || !there {
		return err
	}
	entries, err := os.ReadDir(r.root)
	if err != nil {
		return domain.ErrAttachmentStaging
	}
	for _, entry := range entries {
		// Every one is tried: one that stays does not keep the others.
		if operation.Identifier(entry.Name()) && os.RemoveAll(filepath.Join(r.root, entry.Name())) != nil {
			err = domain.ErrAttachmentStaging
		}
	}
	return err
}

// present reports that the root is there, and refuses one that is no directory
// of this user.
func (r *Repo) present() (bool, error) {
	info, err := os.Lstat(r.root)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil || !info.IsDir() || !owned(info):
		return false, domain.ErrAttachmentStaging
	}
	return true, nil
}

func verify(held task.File) error {
	file, err := open(held.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return domain.ErrAttachmentMissing
	}
	if err != nil {
		return domain.ErrAttachmentStaging
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !single(info) || info.Mode().Perm()&0o077 != 0 {
		return domain.ErrAttachmentStaging
	}
	if info.Size() != held.Bytes {
		return domain.ErrAttachmentMissing
	}
	data, err := io.ReadAll(io.LimitReader(file, held.Bytes+1))
	if err != nil {
		return domain.ErrAttachmentStaging
	}
	if int64(len(data)) != held.Bytes || digest.Of(data) != held.SHA256 {
		return domain.ErrAttachmentMissing
	}
	return nil
}
