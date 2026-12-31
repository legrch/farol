package mutation

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/folder"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ExecuteCommand carries what Check judges, so it converts to CheckQuery.
type ExecuteCommand CheckQuery

type ExecuteResult struct {
	OperationID, WorkspaceID, CallID, TurnID string
	Generation                               uint64
	Phase, Publication                       string
	Receipt                                  *Receipt
	Failure                                  *Failure
}

func (s *Service) Execute(ctx context.Context, cmd ExecuteCommand) (*ExecuteResult, error) {
	r := CheckQuery(cmd)
	if !s.matches(r) {
		return nil, invalid()
	}
	if _, err := s.Check(ctx, r); err != nil {
		return nil, err
	}
	op := convert(r.Operation)
	digest, err := s.digester.Digest(client.MutationDigestInput{WorkspaceID: r.WorkspaceID, Operation: op.Clone()})
	if err != nil || !state.SHA256(digest) {
		return nil, authority.Fail("COMPUTER_MUTATION_FINGERPRINT_FAILED", "operation-store")
	}
	binding := state.Binding{Identity: identity(r), WorkspaceID: r.WorkspaceID, RequestDigest: digest}
	out, err := s.executeBound(ctx, binding, op)
	if err != nil {
		return nil, err
	}
	return taskResponse(r, out), nil
}

type Receipt struct {
	Operation, RelativePath string
	Bytes                   uint64
	Replacements            uint32
	BeforeSHA256            *string
	AfterSHA256             string
	Directory               state.DirectoryIdentity
}

// Failure is a recorded failure. It says nothing of another try: none is ever
// allowed.
type Failure struct {
	Code, Source string
	Directory    state.DirectoryIdentity
}

// executeBound is the single admission/native/publication engine. Task and
// owner Settings select different authority owners, never different retries.
func (s *Service) executeBound(ctx context.Context, binding state.Binding, op state.Operation) (*attemptResult, error) {
	s.gate.Lock()
	prior, published, err := s.attempt.Begin(binding)
	s.gate.Unlock()
	if err != nil {
		return nil, err
	}
	if prior != nil {
		return s.discloseResult(ctx, binding.WorkspaceID, op.Path(), prior, published)
	}
	finish := func(record *state.State, publication string, err error) (*attemptResult, error) {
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
	prepared, err := state.NewPrepared(binding)
	if err != nil {
		return finish(nil, "", invalid())
	}
	admitted, err := s.repository.Admit(ctx, prepared)
	if err != nil || admitted.Record == nil {
		return finish(nil, "", unknown("operation-store"))
	}
	if admitted.Record.Binding() != binding {
		if admitted.Status == repo.MutationExisting && admitted.Record.Binding().Identity == binding.Identity {
			// The journal held this operation before this attempt, which
			// therefore admitted nothing and runs nothing.
			s.gate.Lock()
			s.refusedAsHeld = true
			s.gate.Unlock()
			return finish(nil, "", authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store"))
		}
		return finish(nil, "", unknown("operation-store"))
	}
	record := admitted.Record.Clone()
	if admitted.Status == repo.MutationExisting {
		if _, err := record.Recover(binding); err != nil {
			return finish(nil, "", storeUnavailable())
		}
		// Prepared may still belong to an active peer. Observe unknown without
		// rewriting/tombstoning it or dispatching another execution.
		return finish(&record, "durable", nil)
	}
	if admitted.Status != repo.MutationAdmitted || record.Phase() != state.Prepared {
		return finish(nil, "", unknown("operation-store"))
	}
	var native *store.MutationReceipt
	errGuard := func(ctx context.Context) error {
		_, err := s.current(ctx, binding.WorkspaceID, op.Path(), &descriptor, nil)
		return err
	}
	request := store.MutationRequest{Workspace: descriptor, Operation: op.Clone(), BeforePublish: errGuard,
		WithPublication: func(ctx context.Context, publish func() error) error {
			_, err := s.current(ctx, binding.WorkspaceID, op.Path(), &descriptor, publish)
			return err
		}}
	if err = errGuard(ctx); err == nil {
		native, err = s.native.Mutate(ctx, request)
	}
	terminal, publication, err := s.terminalNative(ctx, op, record, native, err)
	return finish(terminal, publication, err)
}

// terminalNative translates native evidence and makes one terminal save.
// It is called only after the native lifetime has finished.
func (s *Service) terminalNative(ctx context.Context, op state.Operation, record state.State, native *store.MutationReceipt, err error) (*state.State, string, error) {
	var receipt *state.Receipt
	if native != nil {
		receipt = &state.Receipt{Operation: state.Kind(native.Operation), RelativePath: native.RelativePath, Bytes: native.Bytes, Replacements: native.Replacements, BeforeSHA256: cloneHash(native.BeforeSHA256), AfterSHA256: native.AfterSHA256, Directory: native.Directory}
	}
	terminal, err := folder.Terminal(record, op, receipt, err)
	if err != nil || terminal == nil {
		return nil, "", unknown("operation-store")
	}
	publication := "durable"
	// One terminal publication attempt. Memory retains the known result even
	// when persistence acknowledgement is lost; restart never executes Prepared.
	copy := terminal.Clone()
	if err := s.repository.Save(ctx, &copy); err != nil {
		publication = "memory_only"
	}
	return terminal, publication, nil
}

type attemptResult struct {
	Phase, Publication string
	Receipt            *Receipt
	Failure            *Failure
}

func resultOf(record *state.State, publication string) *attemptResult {
	out := &attemptResult{Phase: string(record.Phase()), Publication: publication}
	if receipt := record.Receipt(); receipt != nil {
		out.Receipt = &Receipt{Operation: string(receipt.Operation), RelativePath: receipt.RelativePath, Bytes: receipt.Bytes, Replacements: receipt.Replacements, BeforeSHA256: cloneHash(receipt.BeforeSHA256), AfterSHA256: receipt.AfterSHA256, Directory: receipt.Directory}
	}
	if failure := record.Failure(); failure != nil {
		out.Failure = &Failure{Code: failure.Code, Source: failure.Source, Directory: failure.Directory}
	}
	if record.Phase() == state.Prepared {
		out.Phase = string(state.OutcomeUnknown)
		out.Failure = &Failure{Code: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN", Source: "operation-store"}
	}
	return out
}

func taskResponse(r CheckQuery, out *attemptResult) *ExecuteResult {
	return &ExecuteResult{OperationID: r.OperationID, WorkspaceID: r.WorkspaceID, CallID: r.CallID, TurnID: r.TurnID, Generation: r.Generation,
		Phase: out.Phase, Publication: out.Publication, Receipt: out.Receipt, Failure: out.Failure}
}

func (s *Service) discloseResult(ctx context.Context, workspaceID, path string, record *state.State, publication string) (*attemptResult, error) {
	var response *attemptResult
	_, err := s.current(ctx, workspaceID, path, nil, func() error {
		response = resultOf(record, publication)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return response, nil
}
