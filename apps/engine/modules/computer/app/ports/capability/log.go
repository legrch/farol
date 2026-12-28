package capability

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// What the operations log says was asked of the connector.
const (
	LogStart  = "connection.start"
	LogRepair = "connection.repair"
	LogStop   = "connection.stop"
	LogHealth = "connection.health"
)

// Who the operations log says asked: the owner, or Farol by itself.
const (
	LogOwner = "You"
	LogFarol = "Setup"
)

// ConnectorOperation is one row's subject.
type ConnectorOperation struct{ Kind, Source string }

// ConnectorEnd is what became of an operation as its row says it. The zero
// value is one that did what was asked.
type ConnectorEnd struct {
	// Code is the answer's own; empty where it did what was asked.
	Code string
	// Lost: the end of what was sent is not known, whatever Code alone says.
	Lost bool
}

// The samples of the running connector's health.
const (
	SampleHealthy = "healthy"
	SampleFailed  = "failed"
	SampleUnknown = "unknown"
)

// ConnectorSample is one passive health check of a running connector.
type ConnectorSample struct {
	// Runtime names the connector that was sampled.
	Runtime string
	// State is one of the samples; a check that took none is not told.
	State string
	Took  time.Duration
}

// ConnectorLog writes the rows of the operations log about the connector. No
// method answers an error: a row that cannot be written changes nothing else.
type ConnectorLog interface {
	// Begin writes the pending row of an operation and answers what writes its
	// end.
	Begin(context.Context, ConnectorOperation) (ended func(context.Context, ConnectorEnd))
	// Sampled writes a row where the health of that connector changed.
	Sampled(context.Context, ConnectorSample)
}

// CodexLog writes the row of the operations log about a check of the chosen Codex
// that nobody asked for. It answers no error: a row that cannot be written changes
// nothing else.
type CodexLog interface {
	// Refused writes the schema proof that refused, after a check that took so long.
	Refused(ctx context.Context, refusal settings.SchemaRefusal, took time.Duration)
}
