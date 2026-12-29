// Package observation accepts a retained page result from Chat.
package observation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
)

type Request struct {
	State, Code, Partition string
	Updated                time.Time
}

type Response struct{}

type saver interface {
	SaveObservation(context.Context, settings.SaveObservationCommand) (*settings.SaveObservationResult, error)
}

type Contract struct{ owner saver }

func New(owner saver) *Contract { return &Contract{owner: owner} }

func (c *Contract) Save(ctx context.Context, in Request) (*Response, error) {
	result, err := c.owner.SaveObservation(ctx, settings.SaveObservationCommand{
		State: in.State, Code: in.Code, Partition: in.Partition, Updated: in.Updated,
	})
	if err != nil {
		return nil, err
	}
	if result == nil {
		return nil, failure.New(failure.Unknown, "SETTINGS_WRITE_FAILED")
	}
	return &Response{}, nil
}
