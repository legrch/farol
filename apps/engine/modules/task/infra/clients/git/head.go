//go:build darwin || linux

package git

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

const symbolicRefs = 4 // HEAD among them: Git reads five refs in all

// Head names the commit of a worktree in lowercase hexadecimal. A ref that is
// missing, odd or kept in a reftable is unavailable and never guessed. One that
// moves under the read is read once more; a context that ended is not, and its
// error is kept beside the refusal.
//
// The length of a name is not checked against the repository's object format,
// which would mean reading its configuration. The answer is only shown, or
// compared with a revision a caller names: a corrupt ref equals no name that Git
// gave, and nothing is opened, run or stored by it.
func (Client) Head(ctx context.Context, root task.Root) (string, error) {
	for range 2 {
		id, err := head(ctx, root)
		if err == nil {
			return id, nil
		}
		if errors.Is(err, errReftable) {
			return "", errReftable
		}
		if ended := ctx.Err(); ended != nil {
			return "", fmt.Errorf("%w: %w", domain.ErrUnavailable, ended)
		}
	}
	return "", domain.ErrUnavailable
}

// head is one read of HEAD to the commit it names. It answers only when every
// file it read, and every ref it found absent, is still so at the end.
func head(ctx context.Context, root task.Root) (string, error) {
	r := newReader(ctx)
	defer r.close()
	if err := r.loose(root.GitCommonDirectory); err != nil {
		return "", err
	}
	common, err := r.resolve(root)
	if err != nil {
		return "", err
	}
	line, err := r.line(filepath.Join(r.directoryPath, "HEAD"))
	for followed := 0; err == nil; followed++ {
		name, symbolic := strings.CutPrefix(line, "ref: ")
		if !symbolic {
			break
		}
		if followed == symbolicRefs {
			return "", domain.ErrIdentity
		}
		line, err = r.ref(common, name)
	}
	if err != nil {
		return "", err
	}
	if !objectID(line) {
		return "", domain.ErrIdentity
	}
	if err := r.verify(); err != nil {
		return "", err
	}
	return line, nil
}
