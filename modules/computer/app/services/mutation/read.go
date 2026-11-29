package mutation

import (
	"context"
	"errors"

	"github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/domain/authority"
	state "github.com/legrch/farol/modules/computer/domain/mutation"
)

// ReadRequest includes the original payload solely for exact digest correlation;
// it is never execution permission. Read performs no Admit, Save or native IO.
type ReadRequest = CheckRequest
type ReadResponse = ExecuteResponse

func (s *Service) Read(ctx context.Context, r ReadRequest) (*ReadResponse, error) {
	if !s.matches(r) {
		return nil, invalid()
	}
	if _, err := s.Check(ctx, r); err != nil {
		return nil, err
	}
	return s.observe(ctx, r, "")
}

// DigestQuery asks for the digest of one request.
type DigestQuery struct{ Request CheckRequest }

// DigestResult is the request digest that Read compares with the journal.
type DigestResult struct{ Digest string }

// Digest returns the request digest. A caller that retains it can drop the
// payload and later call ReadDigest.
func (s *Service) Digest(_ context.Context, q DigestQuery) (*DigestResult, error) {
	if s == nil || s.digester == nil {
		return nil, invalid()
	}
	digest, err := s.digester.Digest(digestInput(q.Request))
	if err != nil || !state.SHA256(digest) {
		return nil, authority.Fail("COMPUTER_MUTATION_FINGERPRINT_FAILED", "operation-store")
	}
	return &DigestResult{Digest: digest}, nil
}

// ReadDigestQuery is a Read whose payload was dropped after Digest: Request
// keeps its correlation fields and the target path and hash of its operation,
// and Digest stands for the dropped payload.
type ReadDigestQuery struct {
	Request ReadRequest
	Digest  string
}

// ReadDigestResult carries the same response Read returns.
type ReadDigestResult struct{ Response *ReadResponse }

// ReadDigest runs every authority, workspace and disclosure check Read runs;
// only the payload digest is not recomputed.
func (s *Service) ReadDigest(ctx context.Context, q ReadDigestQuery) (*ReadDigestResult, error) {
	r := q.Request
	if !s.matches(r) || r.Operation == nil || !state.SHA256(q.Digest) {
		return nil, invalid()
	}
	if err := checkIdentity(r); err != nil {
		return nil, err
	}
	out, err := s.observe(ctx, r, q.Digest)
	if err != nil {
		return nil, err
	}
	return &ReadDigestResult{Response: out}, nil
}

// observe is the shared tail of Read and ReadDigest. An empty digest is computed
// from the request after the authority checks, exactly as Read always did.
func (s *Service) observe(ctx context.Context, r ReadRequest, known string) (*ReadResponse, error) {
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
	digest := known
	if digest == "" {
		computed, err := s.Digest(ctx, DigestQuery{Request: r})
		if err != nil {
			return nil, err
		}
		digest = computed.Digest
	}
	expected := bindingFor(r, digest)
	s.gate.Lock()
	if s.binding != nil && *s.binding != expected {
		s.gate.Unlock()
		return nil, authority.Fail("COMPUTER_MUTATION_OPERATION_CONFLICT", "operation-store")
	}
	cached, publication := s.terminal, s.publication
	if cached != nil && cached.Phase() == state.Prepared {
		// A peer may still finish; re-observe this SAME durable key without effects.
		cached = nil
	}
	if cached != nil {
		copy := cached.Clone()
		cached = &copy
	}
	s.gate.Unlock()
	if cached != nil {
		return s.disclose(ctx, r, convert(r.Operation).Path(), cached, publication)
	}
	record, err := s.repository.Load(ctx, expected.Identity)
	if err != nil {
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

func digestInput(r CheckRequest) port.MutationDigestInput {
	return port.MutationDigestInput{WorkspaceID: r.WorkspaceID, Operation: convert(r.Operation)}
}
func bindingFor(r CheckRequest, digest string) state.Binding {
	return state.Binding{Identity: identity(r), WorkspaceID: r.WorkspaceID, RequestDigest: digest}
}
