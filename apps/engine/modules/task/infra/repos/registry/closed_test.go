package registry

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/registry"
)

func TestOfflineInspect(t *testing.T) {
	task := domain.Task{ID: "task", SessionID: "session", TurnID: "turn", Label: "Task", Lifecycle: domain.Completed, Pinned: true}
	cases := []struct {
		name    string
		task    domain.Task
		drained bool
	}{
		{"completed retained", task, true},
		{"running", withLifecycle(task, domain.Running), false},
		{"unknown", withLifecycle(task, domain.Unknown), false},
		{"agent running", withAgent(task, domain.AgentRunning, domain.DeliveryNone), false},
		{"agent pending", withAgent(task, domain.AgentCompleted, domain.DeliveryPending), false},
		{"agent not applicable", withAgent(task, domain.AgentCompleted, domain.DeliveryNone), false},
		{"agent acknowledged", withAgent(task, domain.AgentCompleted, domain.DeliveryAcknowledged), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := encode(domain.Stored{Tasks: []domain.Task{tc.task}}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
			if err != nil {
				t.Fatal(err)
			}
			got, err := InspectOffline(raw)
			if err != nil || got != tc.drained {
				t.Fatalf("InspectOffline = %v, %v; want %v, nil", got, err, tc.drained)
			}
		})
	}
	valid, err := encode(domain.Stored{}, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for name, raw := range map[string][]byte{
		"empty":         nil,
		"malformed":     []byte("{"),
		"future schema": bytes.Replace(valid, []byte(`"schema": 1`), []byte(`"schema": 2`), 1),
		"unknown field": bytes.Replace(valid, []byte(`"schema": 1`), []byte(`"extra": true, "schema": 1`), 1),
		"oversized":     append(bytes.Clone(valid), bytes.Repeat([]byte(" "), maxBytes)...),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := InspectOffline(raw)
			if got || !errors.Is(err, repo.ErrRegistryCorrupt) {
				t.Fatalf("InspectOffline = %v, %v; want false, corrupt", got, err)
			}
		})
	}
}

func withLifecycle(task domain.Task, lifecycle domain.Lifecycle) domain.Task {
	task.Lifecycle = lifecycle
	return task
}
func withAgent(task domain.Task, phase domain.AgentPhase, delivery domain.Delivery) domain.Task {
	task.Agent = domain.AgentSummary{Presence: domain.Reported, Phase: phase, WorkspaceID: "workspace", Delivery: delivery, Enforcement: domain.EnforcementNone}
	return task
}
