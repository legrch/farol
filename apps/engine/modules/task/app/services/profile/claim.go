package profile

import (
	"context"
	"errors"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// Read binds one publication to the lifetime asked to claim it. Only this
// composition receives the reader of a successful claim.
type Read struct {
	Lifetime *Service
	Reader   any
	Origin   codex.ProfileOrigin
	Source   clientport.ProfileSource
}

type ClaimCommand struct{}

type ClaimResult struct{}

// Claim retains one lazy original client, with no Task owner, journal admission
// or Chat parent selection. Exact duplicates share the reader; failure, changed
// selection and unknown transport never replace the lifetime.
func (c *Read) Claim(ctx context.Context, _ ClaimCommand) (*ClaimResult, error) {
	s := c.Lifetime
	c.Reader = nil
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
		c.Reader = retained.reader
		return &ClaimResult{}, nil
	}
	claimed := &slot{source: seal.Source, snapshot: seal.Snapshot, selected: seal.Selected, err: task.ErrUnavailable}
	s.read = claimed
	client, err := s.d.Clients.Open(seal.Selection, grant, func(context.Context, task.Intent) error {
		return task.ErrUnsupported // Permanently read-only; no Task dispatch authority.
	})
	defer s.closeUnregistered(ctx, client)
	if err != nil || client == nil || s.clients[client].purpose != "" {
		if errors.Is(err, task.ErrUnknown) {
			claimed.err = task.ErrUnknown
		}
		return nil, claimed.err
	}
	reader, err := seal.Reader(client, grant)
	if err != nil || reader == nil {
		return nil, claimed.err
	}
	s.clients[client] = registration{purpose: selectedRead}
	claimed.reader, claimed.err = reader, nil
	c.Reader = reader
	return &ClaimResult{}, nil
}

// selectedRead marks the read's client among the owned ones.
const selectedRead = "selected-read"

// slot seals the source and exact reference for the lifetime. Its client is
// registered only after reader construction. Failed claims keep their error.
type slot struct {
	source, snapshot, selected, reader any
	err                                error
}
