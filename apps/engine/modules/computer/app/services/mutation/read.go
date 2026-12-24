package mutation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	state "github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// ReadQuery includes the original payload solely for exact digest correlation;
// it is never execution permission. Read performs no Admit, Save or native IO.
type ReadQuery CheckQuery

// ReadResult has the fields of the attempt's ExecuteResult.
type ReadResult ExecuteResult

func (s *Service) Read(ctx context.Context, query ReadQuery) (*ReadResult, error) {
	r := CheckQuery(query)
	if !s.matches(r) {
		return nil, invalid()
	}
	if _, err := s.Check(ctx, r); err != nil {
		return nil, err
	}
	if _, err := s.current(ctx, r.WorkspaceID, convert(r.Operation).Path(), nil, nil); err != nil {
		return nil, err
	}
	s.gate.Lock()
	if s.pending {
		s.gate.Unlock()
		return nil, authority.Fail("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
	}
	s.gate.Unlock()
	// Execute's terminal observer must not be used: missing records must remain
	// missing, and a read must never become a dispatch after restart.
	digest, err := s.digester.Digest(digestInput(r))
	if err != nil || !state.SHA256(digest) {
		return nil, authority.Fail("COMPUTER_MUTATION_FINGERPRINT_FAILED", "operation-store")
	}
	expected := bindingFor(r, digest)
	held, err := s.retained(expected)
	if err != nil {
		return nil, err
	}
	if held.record != nil {
		return s.disclose(ctx, r, convert(r.Operation).Path(), held.record, held.publication)
	}
	record, loadErr := s.repository.Load(ctx, expected.Identity)
	// An attempt can start or end while the journal is read, so what it retained
	// is asked again before the journal's answer is believed.
	if held, err = s.retained(expected); err != nil {
		return nil, err
	}
	if held.record != nil {
		return s.disclose(ctx, r, convert(r.Operation).Path(), held.record, held.publication)
	}
	if held.blocked != nil && !recorded(record, loadErr, expected) {
		// This attempt was already lost or refused. A journal that shows nothing,
		// an unfinished record or an error must not replace what it retained.
		return nil, held.blocked
	}
	if loadErr != nil {
		return nil, storeUnavailable()
	}
	if record == nil {
		return nil, authority.Fail("COMPUTER_MUTATION_OPERATION_NOT_FOUND", "operation-store")
	}
	if _, err := record.Recover(expected); err != nil {
		var classified *authority.Failure
		if errors.As(err, &classified) {
			return nil, err
		}
		return nil, storeUnavailable()
	}
	return s.disclose(ctx, r, convert(r.Operation).Path(), record, "durable")
}

// retention is what this service's own attempt left: a settled record with its
// publication, or the answer of an attempt that has none.
type retention struct {
	record      *state.State
	publication string
	blocked     error
}

// retained reads the attempt's facts in one hold of the gate. A Prepared record
// is not settled: a peer may still finish it, so the journal is asked again for
// the SAME durable key without effects.
func (s *Service) retained(expected state.Binding) (retention, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if s.binding != nil && *s.binding != expected {
		return retention{}, authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
	}
	if s.pending {
		return retention{}, authority.Fail("COMPUTER_MUTATION_IN_PROGRESS", "operation-store")
	}
	if s.terminal != nil && s.terminal.Phase() != state.Prepared {
		copy := s.terminal.Clone()
		return retention{record: &copy, publication: s.publication}, nil
	}
	return retention{blocked: s.blocked}, nil
}

// recorded reports whether the journal holds the finished record of exactly this
// request.
func recorded(record *state.State, err error, expected state.Binding) bool {
	if err != nil || record == nil || record.Phase() == state.Prepared {
		return false
	}
	_, err = record.Recover(expected)
	return err == nil
}

func digestInput(r CheckQuery) client.MutationDigestInput {
	return client.MutationDigestInput{WorkspaceID: r.WorkspaceID, Operation: convert(r.Operation)}
}
func bindingFor(r CheckQuery, digest string) state.Binding {
	return state.Binding{Identity: identity(r), WorkspaceID: r.WorkspaceID, RequestDigest: digest}
}
