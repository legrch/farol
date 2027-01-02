package filesystem

import (
	"context"
	"strconv"

	"golang.org/x/sys/unix"

	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/workspace"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/walk"
	"github.com/legrch/farol/pkg/descriptor"
)

// ObserveRoot reopens one already selected physical root without following any
// component link. It grants no access and returns no file content. Consumers
// must still check their current authority before and after this observation.
func ObserveRoot(ctx context.Context, selected workspace.Root) (workspace.Root, error) {
	if ctx == nil {
		return workspace.Root{}, walk.Refusal("WORKSPACE_INVALID_REQUEST")
	}
	if err := walk.Cancelled(ctx); err != nil {
		return workspace.Root{}, err
	}
	place := clientport.Descriptor{
		Root:         selected.Path,
		ApprovedRoot: selected,
	}
	fd, err := walk.OpenRoot(place)
	if err != nil {
		return workspace.Root{}, err
	}
	defer unix.Close(fd)
	opened, err := descriptor.Stat(fd)
	if err != nil {
		return workspace.Root{}, walk.Refusal("WORKSPACE_PATH_REFUSED")
	}
	if err := walk.Cancelled(ctx); err != nil {
		return workspace.Root{}, err
	}
	if err := walk.RecheckRoot(place, opened); err != nil {
		return workspace.Root{}, err
	}
	if err := walk.Cancelled(ctx); err != nil {
		return workspace.Root{}, err
	}
	return workspace.Root{
		Path:   selected.Path,
		Device: strconv.FormatUint(uint64(opened.Dev), 10),
		Inode:  strconv.FormatUint(uint64(opened.Ino), 10),
	}, nil
}
