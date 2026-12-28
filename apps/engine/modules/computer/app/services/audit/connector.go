package audit

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

// Connectors is the log as the owner of the connector's starts tells it. It
// writes one pending row and one observed row of an operation, and one row for
// each change of the running connector's health. A row that cannot be written is
// left out; the log counts it and nothing else happens.
type Connectors struct {
	log   *Service
	newID func() string
	now   func() time.Time

	// gate guards the health last told, and of which connector.
	gate            Gate
	runtime, health string
}

var _ capability.ConnectorLog = (*Connectors)(nil)

// NewConnectors writes over the one log of this backend. gate is not that
// of the log: a row is written while it is held.
func NewConnectors(log *Service, gate Gate, newID func() string, now func() time.Time) *Connectors {
	return &Connectors{log: log, gate: gate, newID: newID, now: now}
}

// write appends one row. It is written whatever became of ctx.
func (c *Connectors) write(ctx context.Context, operation capability.ConnectorOperation, outcome, code string,
	took time.Duration, lifecycle *audit.Lifecycle) {
	milliseconds := max(took.Round(time.Millisecond).Milliseconds(), 0)
	event := audit.Event{At: c.now().UnixMilli(), DurationMs: milliseconds, Source: operation.Source, Kind: operation.Kind,
		Stated: audit.Statement{Outcome: outcome}, Lifecycle: lifecycle}
	if code != "" {
		event.Stated.Code = &code
	}
	// An answer that is lost or a disk that refuses is counted by the log's
	// owner; the row is never written again.
	_, _ = c.log.Append(context.WithoutCancel(ctx), AppendCommand{Items: []Item{{Event: audit.Marshal(event)}}})
}

// Begin writes the pending row and answers what writes the observed one, once.
func (c *Connectors) Begin(ctx context.Context, operation capability.ConnectorOperation) func(context.Context, capability.ConnectorEnd) {
	id, begun := c.newID(), c.now()
	c.write(ctx, operation, audit.OutcomePending, "", 0, &audit.Lifecycle{ID: id, Phase: "started"})
	// Filled by the first end told; there is no second.
	told := make(chan struct{}, 1)
	return func(ctx context.Context, end capability.ConnectorEnd) {
		select {
		case told <- struct{}{}:
			outcome, code := audit.Settled(end.Code, end.Lost)
			c.write(ctx, operation, outcome, code, c.now().Sub(begun), &audit.Lifecycle{ID: id, Phase: "observed"})
		default:
		}
	}
}

// Sampled writes a row where the health of this connector changed. Every
// connector begins as healthy.
func (c *Connectors) Sampled(ctx context.Context, sample capability.ConnectorSample) {
	var code string
	switch sample.State {
	case capability.SampleHealthy:
	case capability.SampleFailed:
		code = "CONNECTION_HEALTH_FAILED"
	case capability.SampleUnknown:
		code = "OPERATION_OUTCOME_UNKNOWN"
	default:
		return
	}
	c.gate.Lock()
	defer c.gate.Unlock()
	if c.runtime != sample.Runtime || c.health == "" {
		c.runtime, c.health = sample.Runtime, capability.SampleHealthy
	}
	if c.health == sample.State {
		return
	}
	c.health = sample.State
	outcome, recorded := audit.Settled(code, false)
	c.write(ctx, capability.ConnectorOperation{Kind: capability.LogHealth, Source: capability.LogFarol},
		outcome, recorded, sample.Took, nil)
}
