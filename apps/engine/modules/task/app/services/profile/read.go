package profile

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// selectedRead marks the read's client among the owned ones.
const selectedRead = "selected-read"

// slot seals the source and exact reference for the lifetime. Its client is
// owned by the same map and Close, a failed selection included.
type slot struct {
	source, snapshot, selected, reader any
	err                                error
}

// ClaimCommand selects one published read. Origin is that of the source; only
// this lifetime's own is claimed.
type ClaimCommand struct {
	Origin codex.ProfileOrigin
	Source clientport.ProfileSource
}

type ClaimResult struct{ Reader any }

// Claim retains one lazy original client, with no Task owner, journal admission
// or Chat parent selection. Exact duplicates share the reader; failure, changed
// selection and unknown transport never replace the lifetime.
func (s *Service) Claim(ctx context.Context, c ClaimCommand) (*ClaimResult, error) {
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	if !s.own(c.Origin) {
		return nil, task.ErrIdentity
	}
	seal, err := c.Source.Seal(ctx)
	if err != nil {
		return nil, err
	}
	if seal.Selection.Binding().ProfileID != s.d.ProfileID {
		return nil, task.ErrIdentity
	}
	check, err := seal.Authority(s.available)
	if err != nil {
		return nil, err
	}
	grant := func(ctx context.Context, binding task.Binding) error {
		if err := s.available(ctx); err != nil {
			return err
		}
		if err := check(ctx, binding); err != nil {
			return err
		}
		return s.available(ctx)
	}

	// Only inert construction and registration run under the gate: no clock,
	// Verifier, authority callback or provider work. Close cannot snapshot clients
	// between the claim and registration. A claimed failure remains terminal.
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	if err := s.available(ctx); err != nil {
		return nil, err
	}
	if s.d.Clients == nil {
		return nil, task.ErrUnavailable
	}
	if retained := s.read; retained != nil {
		if retained.source != seal.Source || retained.snapshot != seal.Snapshot || retained.selected != seal.Selected {
			return nil, task.ErrIdentity
		}
		if retained.err != nil {
			return nil, retained.err
		}
		return &ClaimResult{Reader: retained.reader}, nil
	}
	claimed := &slot{source: seal.Source, snapshot: seal.Snapshot, selected: seal.Selected, err: task.ErrUnavailable}
	s.read = claimed
	client, err := s.d.Clients.Open(seal.Selection, grant, func(context.Context, task.Intent) error {
		return task.ErrUnsupported // Permanently read-only; no Task dispatch authority.
	})
	if client != nil {
		if _, taken := s.clients[client]; taken {
			return nil, claimed.err
		}
		// Register even a client returned alongside an error before any fallible
		// reader composition. The original Close path owns all such clients.
		s.clients[client] = selectedRead
	}
	if err != nil || client == nil {
		if errors.Is(err, task.ErrUnknown) {
			claimed.err = task.ErrUnknown
		}
		return nil, claimed.err
	}
	reader, err := seal.Reader(client, grant)
	if err != nil {
		return nil, claimed.err
	}
	claimed.reader, claimed.err = reader, nil
	return &ClaimResult{Reader: reader}, nil
}

// UnattemptedQuery is the outcome of one selected read selection.
type UnattemptedQuery struct {
	// Selected says a reader was produced.
	Selected bool
	Failure  error
}

type UnattemptedResult struct{ Unattempted bool }

// Unattempted reports whether a refused selection preceded any attempt of the
// selected read's provider client. The read slot is claimed BEFORE that client's
// factory and registration, so its absence under the same gate proves none was
// attempted. The clients of Chat turns and of the handoff are not the read's:
// Close ends them and reports their failures whatever this answers.
func (s *Service) Unattempted(_ context.Context, q UnattemptedQuery) (*UnattemptedResult, error) {
	if s == nil {
		return nil, task.ErrUnavailable
	}
	if q.Selected || q.Failure != task.ErrUnavailable {
		return &UnattemptedResult{}, nil
	}
	s.d.Gate.Lock()
	defer s.d.Gate.Unlock()
	return &UnattemptedResult{Unattempted: !s.d.Closed.Load() && s.read == nil}, nil
}

// Reads hands the selected-read service one lifetime and the publication that
// is claimed from it over the service's own scratch.
type Reads struct {
	// Published reports that composition holds a publication at all.
	Published bool
	// Open opens the lifetime and returns the claim over a scratch. It answers
	// no lifetime when none was opened.
	Open func() (*Service, func(store.SelectedScratch) ClaimCommand, error)
	// Port shapes the reader a claim hands back.
	Port     func(any) clientport.SelectedReader
	lifetime *Service
	claim    func(store.SelectedScratch) ClaimCommand
}

var (
	_ capability.SelectedProfiles = (*Reads)(nil)
	_ capability.SelectedSource   = (*Reads)(nil)
)

// OpenSelected opens nothing without a publication. A lifetime returned beside
// an error is still retained, so the caller closes it.
func (r *Reads) OpenSelected(context.Context) (capability.SelectedSource, error) {
	if !r.Published {
		return nil, task.ErrUnavailable
	}
	lifetime, claim, err := r.Open()
	if lifetime == nil {
		return nil, err
	}
	r.lifetime, r.claim = lifetime, claim
	return r, err
}

// Select claims the lifetime's one read over this scratch and says whether a
// refusal preceded any provider client attempt.
func (r *Reads) Select(ctx context.Context, root store.SelectedScratch) (capability.SelectedSelection, error) {
	claimed, err := r.lifetime.Claim(ctx, r.claim(root))
	var reader any
	if claimed != nil {
		reader = claimed.Reader
	}
	selected := capability.SelectedSelection{Reader: r.Port(reader)}
	claim, _ := r.lifetime.Unattempted(ctx, UnattemptedQuery{Selected: reader != nil, Failure: err})
	selected.Unattempted = claim.Unattempted
	return selected, err
}

// Close retires the lifetime that was opened for the read.
func (r *Reads) Close(ctx context.Context) error {
	_, err := r.lifetime.Close(ctx, CloseCommand{})
	return err
}
