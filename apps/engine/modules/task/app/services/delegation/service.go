// Package delegation judges which admission applies to one selected coding task.
package delegation

import (
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Service holds the one scope trusted composition selected; no request can
// replace it.
type Service struct{ selected task.CurrentBinding }

func New(selected task.CurrentBinding) *Service { return &Service{selected} }
