//go:build unix

package tunnel

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/connection"
)

func report(instance string) string {
	return `{"schema_version":1,"live":true,"ready":true,"snapshot_at":"2026-10-18T12:00:00Z",` +
		`"runtime":{"instance_id":"` + instance + `","started_at":"2026-10-18T11:00:00Z","lifecycle":"running"}}`
}

func TestHealthKeepsTheFirstInstanceOfOneTunnel(t *testing.T) {
	h := newHarness(t, "leave")
	ctx := context.Background()
	h.report.Store(report("first"))
	if h.supervisor.Health(ctx) != nil {
		t.Fatal("health without a tunnel")
	}
	h.report.Store("")
	h.metrics.Store("")
	h.ready()
	if h.supervisor.Health(ctx) != nil {
		t.Fatal("health before any instance is known")
	}
	generation := h.supervisor.State().RuntimeGeneration
	h.report.Store(report("first"))
	health := h.supervisor.Health(ctx)
	if health == nil || health.RuntimeGeneration != generation || health.ExpectedInstanceID != "first" ||
		health.Snapshot == nil || health.Snapshot.RuntimeInstanceID != "first" {
		t.Fatalf("health: %+v", health)
	}
	h.report.Store(report("second"))
	health = h.supervisor.Health(ctx)
	if health == nil || health.ExpectedInstanceID != "first" || health.Snapshot.RuntimeInstanceID != "second" {
		t.Fatalf("health: %+v", health)
	}
	h.report.Store("")
	h.metrics.Store("")
	if health = h.supervisor.Health(ctx); health == nil || health.ExpectedInstanceID != "first" || health.Snapshot != nil {
		t.Fatalf("health: %+v", health)
	}
	// A read that outlives its tunnel answers nothing.
	real := h.supervisor.system.health
	h.supervisor.system.health = func(ctx context.Context, base string) *connection.Sample {
		snapshot := real(ctx, base)
		must(t, h.supervisor.Stop())
		return snapshot
	}
	h.report.Store(report("first"))
	if h.supervisor.Health(ctx) != nil {
		t.Fatal("health of a stopped tunnel")
	}
	h.supervisor.system.health = real
	h.ready()
	h.report.Store(report("third"))
	if health = h.supervisor.Health(ctx); health == nil || health.ExpectedInstanceID != "third" {
		t.Fatalf("a new tunnel kept the old instance: %+v", health)
	}
	h.write("leave", "")
	if !eventually(func() bool { return h.supervisor.State().Exit != nil }) || h.supervisor.Health(ctx) != nil {
		t.Fatal("health of an ended client")
	}
}
