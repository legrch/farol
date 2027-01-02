package staging

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/task"
	"github.com/legrch/farol/pkg/durable"
)

// StageFiles copies the selected files into the operation's own new directory. On a
// failure nothing of the operation stays, or the failure is domain.ErrAttachmentLeftover.
func (r *Repo) StageFiles(ctx context.Context, p repoport.StageFilesParams) (files []task.File, err error) {
	if !operation.Identifier(p.ID) {
		return nil, domain.ErrAttachmentStaging
	}
	if err := task.Selection(p.Paths); err != nil {
		return nil, err
	}
	if err := private(r.root); err != nil {
		return nil, err
	}
	own := filepath.Join(r.root, p.ID)
	if os.Mkdir(own, 0o700) != nil {
		return nil, domain.ErrAttachmentStaging
	}
	defer func() {
		if err != nil {
			files = nil
			if os.RemoveAll(own) != nil {
				err = domain.ErrAttachmentLeftover
			}
		}
	}()
	names, total := map[string]bool{}, int64(0)
	for _, source := range p.Paths {
		if ctx.Err() != nil {
			return nil, domain.ErrAttachmentStaging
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
			return nil, domain.ErrAttachmentSelection
		}
		names[name] = true
		if total += int64(len(data)); total > task.MaxTotalBytes {
			return nil, domain.ErrAttachmentSize
		}
		target := filepath.Join(own, name)
		if write(target, data) != nil {
			return nil, domain.ErrAttachmentStaging
		}
		files = append(files, task.File{
			Name:   name,
			MIME:   kind,
			Bytes:  int64(len(data)),
			SHA256: digest.Of(data),
			Path:   target,
		})
	}
	return files, nil
}

// selected reads one file the owner picked: a plain file of this user with one
// name, within the limit and unchanged while it is read.
func selected(source string) (name string, data []byte, err error) {
	if !filepath.IsAbs(source) || strings.ContainsRune(source, 0) {
		return "", nil, domain.ErrAttachmentSelection
	}
	name = filepath.Base(source)
	// A name that is not text could not be told to the desktop as it is.
	if name == "." || name == ".." || name == string(filepath.Separator) || !utf8.ValidString(name) {
		return "", nil, domain.ErrAttachmentSelection
	}
	file, err := open(source)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, domain.ErrAttachmentMissing
	}
	if err != nil {
		return "", nil, domain.ErrAttachmentSelection
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", nil, domain.ErrAttachmentStaging
	}
	switch {
	case !single(info):
		return "", nil, domain.ErrAttachmentSelection
	case info.Size() <= 0:
		return "", nil, domain.ErrAttachmentSelection
	case info.Size() > task.MaxFileBytes:
		return "", nil, domain.ErrAttachmentSize
	}
	data, err = io.ReadAll(io.LimitReader(file, info.Size()+1))
	if err != nil || int64(len(data)) != info.Size() {
		return "", nil, domain.ErrAttachmentStaging
	}
	return name, data, nil
}

func write(target string, data []byte) error {
	file, err := create(target)
	if err != nil {
		return err
	}
	return durable.Write(file, data, file.Sync)
}
