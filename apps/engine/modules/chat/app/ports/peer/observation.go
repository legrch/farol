package peer

import (
	"context"
	"time"
)

// Observations saves the shared journal's page evidence in Computer.
type Observations interface {
	Save(context.Context, Observation) error
}

type Observation struct {
	State     string
	Code      string
	Partition string
	Updated   time.Time
}
