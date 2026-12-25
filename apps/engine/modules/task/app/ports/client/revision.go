package client

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Revisions reads the Git revision a folder is at. The answer holds for one
// moment: nothing keeps the folder at it.
type Revisions interface {
	// Head names the commit of a writer folder, in lowercase hexadecimal.
	Head(context.Context, task.Root) (string, error)
}
