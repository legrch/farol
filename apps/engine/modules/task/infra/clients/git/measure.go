//go:build darwin || linux

package git

import (
	"strconv"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	filesystemclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/filesystem"
)

// Measure answers a directory that is no link and is reached through none.
func (Client) Measure(path string) (task.Root, error) {
	st, n, err := filesystemclient.Metadata(path)
	if err != nil || !st.IsDir() {
		return task.Root{}, domain.ErrIdentity
	}
	return task.Root{
		Path:   path,
		Device: strconv.FormatUint(uint64(n.Dev), 10),
		Inode:  strconv.FormatUint(n.Ino, 10),
	}, nil
}
