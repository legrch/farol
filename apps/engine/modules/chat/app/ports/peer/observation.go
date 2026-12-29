package peer

import (
	"context"
	"time"
)

// SaveObservation saves the shared journal's page evidence in Computer.
type SaveObservation func(context.Context, Observation) error

type Observation struct {
	State, Code, Partition string
	Updated                time.Time
}
