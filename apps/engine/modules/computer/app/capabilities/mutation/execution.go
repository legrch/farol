package mutation

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	"github.com/legrch/farol/apps/engine/kernel/app/pkg/gate"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// engine is the engine of ONE selected attempt.
type engine struct {
	lease      capabilityport.Execution
	owner      *ownerAuthority
	gate       gate.Gate
	clock      clock.Clock
	repository repoport.MutationRepository
	native     clientport.MutableWorkspace
	digester   clientport.MutationDigester
	selected   authority.Binding
	deadline   time.Time
	attempt    folder.Attempt
	// refusedAsHeld: the journal held the operation under another binding.
	refusedAsHeld bool
}

// New captures a trusted, already selected ordinary lease. It does
// not mint authority, select an owner by request ID, or renew an existing lease.
func newEngine(lease capabilityport.Execution, repository repoport.MutationRepository, native clientport.MutableWorkspace, digester clientport.MutationDigester, lock gate.Gate, watch clock.Clock) (*engine, error) {
	if lease == nil || repository == nil || native == nil || digester == nil || lock == nil || watch == nil {
		return nil, invalid()
	}
	b := lease.Binding()
	if !mutation.Identifier(b.OwnerID, 80) || !mutation.Identifier(b.SessionID, 160) || !mutation.Identifier(b.TaskID, 160) || !mutation.Identifier(b.ParticipantID, 160) || !mutation.Identifier(b.TurnID, 160) || b.TaskEpoch > mutation.MaxSafeInteger {
		return nil, invalid()
	}
	now := watch.Now()
	deadline := lease.Deadline()
	if now.UnixMilli() <= 0 || uint64(now.UnixMilli()) > mutation.MaxSafeInteger || !now.Before(deadline) || deadline.UnixMilli() <= 0 || uint64(deadline.UnixMilli()) > mutation.MaxSafeInteger || deadline.After(now.Add(authority.OrdinaryExecutionLifetime)) {
		return nil, authority.Fail("AUTHORITY_EXPIRED", "task-grant")
	}
	return &engine{
		lease:      lease,
		selected:   b,
		deadline:   deadline,
		repository: repository,
		native:     native,
		digester:   digester,
		gate:       lock,
		clock:      watch,
	}, nil
}

func (s *engine) bind(edit folder.Edit, id mutation.Identity, generation uint64, origin mutation.ConnectorOrigin) (mutation.Binding, error) {
	digest, err := s.digester.Digest(clientport.MutationDigestInput{
		WorkspaceID: edit.Workspace(),
		Operation:   edit.Operation(),
	})
	if err != nil || !mutation.SHA256(digest) {
		return mutation.Binding{}, authority.Fail("COMPUTER_MUTATION_FINGERPRINT_FAILED", "operation-store")
	}
	return edit.Binding(id, generation, origin, digest), nil
}

// executeBound is the single admission/native/publication engine. The connector
// and the owner Settings select different authority owners, never different retries.
func (s *engine) executeBound(ctx context.Context, binding mutation.Binding, op mutation.Operation) (*mutation.Outcome, error) {
	s.gate.Lock()
	prior, published, err := s.attempt.Begin(binding)
	s.gate.Unlock()
	if err != nil {
		return nil, err
	}
	if prior != nil {
		return s.discloseResult(ctx, binding.WorkspaceID, op.Path(), prior, published)
	}
	finish := func(record *mutation.State, publication string, err error) (*mutation.Outcome, error) {
		s.gate.Lock()
		record, publication, err = s.attempt.Finish(record, publication, err)
		s.gate.Unlock()
		if err != nil {
			return nil, err
		}
		return s.discloseResult(ctx, binding.WorkspaceID, op.Path(), record, publication)
	}
	descriptor, err := s.current(ctx, binding.WorkspaceID, op.Path(), nil, nil)
	if err != nil {
		return finish(nil, "", err)
	}
	prepared, err := mutation.NewPrepared(binding)
	if err != nil {
		return finish(nil, "", invalid())
	}
	admitted, err := s.repository.AdmitMutation(ctx, prepared)
	if err != nil {
		return finish(nil, "", unknown("operation-store"))
	}
	conflict := admitted.Status == repoport.MutationExisting && admitted.Record != nil &&
		admitted.Record.Binding().Identity == binding.Identity && admitted.Record.Binding() != binding
	if admitted.Status == repoport.MutationHeld || conflict {
		// The journal held this operation before this attempt, which therefore
		// admitted nothing and runs nothing.
		s.gate.Lock()
		s.refusedAsHeld = true
		s.gate.Unlock()
		return finish(nil, "", authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store"))
	}
	if admitted.Record == nil || admitted.Record.Binding() != binding {
		return finish(nil, "", unknown("operation-store"))
	}
	record := admitted.Record.Clone()
	if admitted.Status == repoport.MutationExisting {
		if _, err := record.Recover(binding); err != nil {
			return finish(nil, "", storeUnavailable())
		}
		// Prepared may still belong to an active peer. Observe unknown without
		// rewriting/tombstoning it or dispatching another execution.
		return finish(&record, "durable", nil)
	}
	if admitted.Status != repoport.MutationAdmitted || record.Phase() != mutation.Prepared {
		return finish(nil, "", unknown("operation-store"))
	}
	var native *mutation.Receipt
	errGuard := func(ctx context.Context) error {
		_, err := s.current(ctx, binding.WorkspaceID, op.Path(), &descriptor, nil)
		return err
	}
	request := clientport.MutateParams{
		Workspace:     descriptor,
		Operation:     op.Clone(),
		BeforePublish: errGuard,
		WithPublication: func(ctx context.Context, publish func() error) error {
			_, err := s.current(ctx, binding.WorkspaceID, op.Path(), &descriptor, publish)
			return err
		},
	}
	if err = errGuard(ctx); err == nil {
		native, err = s.native.Mutate(ctx, request)
	}
	terminal, publication, err := s.terminalNative(ctx, op, record, native, err)
	return finish(terminal, publication, err)
}

// terminalNative translates native evidence and makes one terminal save.
// It is called only after the native lifetime has finished.
func (s *engine) terminalNative(ctx context.Context, op mutation.Operation, record mutation.State, native *mutation.Receipt, err error) (*mutation.State, string, error) {
	var receipt *mutation.Receipt
	if native != nil {
		receipt = new(native.Clone())
	}
	terminal, err := folder.Terminal(record, op, receipt, err)
	if err != nil || terminal == nil {
		return nil, "", unknown("operation-store")
	}
	publication := "durable"
	// One terminal publication attempt. Memory retains the known result even
	// when persistence acknowledgement is lost; restart never executes Prepared.
	copy := terminal.Clone()
	if err := s.repository.SaveMutation(ctx, &copy); err != nil {
		publication = "memory_only"
	}
	return terminal, publication, nil
}

func (s *engine) discloseResult(ctx context.Context, workspaceID, path string, record *mutation.State, publication string) (*mutation.Outcome, error) {
	var response *mutation.Outcome
	_, err := s.current(ctx, workspaceID, path, nil, func() error {
		response = mutation.OutcomeOf(record, publication)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}

// lookup checks for a final answer before reading the journal.
func (s *engine) lookup() (*mutation.State, string, error) {
	if s == nil {
		return nil, "", nil
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	return s.attempt.Lookup()
}

// inspect reconciles a cold read with the attempt under its gate. A result
// retained while the load was in flight wins over the disk copy.
func (s *engine) inspect(loaded *mutation.State) (*mutation.State, string, error) {
	if s == nil {
		return loaded, "durable", nil
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	return s.attempt.Inspect(loaded)
}
