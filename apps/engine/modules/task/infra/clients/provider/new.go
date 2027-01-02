package provider

import (
	"context"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// New makes a gate of one dispatch alone, which record is called through.
func (Client) New(record func(context.Context, task.Reference) error) clientport.Progress {
	return &progress{record: record}
}
