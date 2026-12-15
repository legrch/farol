package boot

import (
	"context"
	"sync"

	workspacect "github.com/legrch/farol/modules/computer/contracts/workspace"
	connectordomain "github.com/legrch/farol/modules/computer/domain/connector"
	"github.com/legrch/farol/transport/desktop"
)

// selfTestRegistry retains the original in-memory owner across duplicate IPC
// calls. It is bounded and never turns a lost admission into a new execution.
// Durable observation after restart is a separate read-only path.
type selfTestRegistry struct {
	mu      sync.Mutex
	entries map[string]*durableSelfTestExecution
}

func (s *computerConnector) selectSelfTest(ctx context.Context, slot *connectorSlot, workspace, operation string, publication connectordomain.Publication) (*durableSelfTestExecution, error) {
	selected, err := s.newConnectorSelfTest(ctx, slot, workspace, operation, publication)
	if err != nil {
		return nil, err
	}
	r := &s.selfTests
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing := r.entries[operation]; existing != nil {
		if existing.binding != selected.binding {
			return nil, mutationInvalid()
		}
		return existing, nil
	}
	if len(r.entries) >= 256 {
		return nil, workspacect.StoreUnavailable()
	}
	if r.entries == nil {
		r.entries = make(map[string]*durableSelfTestExecution)
	}
	r.entries[operation] = selected
	return selected, nil
}

// Only the owner created by this process's original reservation can consume
// the in-memory permit. A new factory selection never reconstructs it.
func (s *computerConnector) reservedSelfTest(slot *connectorSlot, workspace, operation string, publication connectordomain.Publication) (*durableSelfTestExecution, error) {
	if s == nil || slot == nil || slot.Attachment().guard == nil || slot.Publication() != publication {
		return nil, mutationInvalid()
	}
	s.selfTests.mu.Lock()
	defer s.selfTests.mu.Unlock()
	execution := s.selfTests.entries[operation]
	if execution == nil || execution.binding.Identity.OperationID != operation || execution.binding.WorkspaceID != workspace || desktop.Decimal(execution.binding.ComputerGeneration) != publication.Generation || execution.execution == nil || execution.originSlot != slot || execution.originPublication != publication {
		return nil, workspacect.StoreUnavailable()
	}
	return execution, nil
}
