package container

import (
	"context"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// Real Root/execution/connector/Settings policy with deterministic Store/native
// doubles. The separate native test must qualify durable Store semantics.
type renewalStoreFixture struct {
	*settingsStoreFixture
	updates       int
	commitFailure error
	beforeUpdate  func() error
	afterUpdate   func()
}

func (s *renewalStoreFixture) UpdateApproval(ctx context.Context, revision uint64, a authority.Approval) error {
	return s.updateApproval(ctx, revision, a, func(publish func() error) error { return publish() })
}

func (s *renewalStoreFixture) UpdateApprovalWithPublication(ctx context.Context, revision uint64, a authority.Approval, withPublication func(func() error) error) error {
	return s.updateApproval(ctx, revision, a, withPublication)
}

func (s *renewalStoreFixture) updateApproval(ctx context.Context, revision uint64, a authority.Approval, withPublication func(func() error) error) error {
	s.updates++
	if s.beforeUpdate != nil {
		if err := s.beforeUpdate(); err != nil {
			return err
		}
	}
	if ctx.Err() != nil {
		return authority.Fail("WORKSPACE_REQUEST_CANCELLED", "native-workspace")
	}
	if revision != s.revision || !authority.SameApprovalPolicy(s.approval, a) {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if err := withPublication(func() error {
		s.approval = a.Clone()
		s.PutApproval(a)
		s.revision++
		return nil
	}); err != nil {
		return authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "authority-store")
	}
	if s.afterUpdate != nil {
		s.afterUpdate()
	}
	return s.commitFailure
}

func renewalFixture(t *testing.T, renewable bool) (*computerConnector, *renewalStoreFixture, *connectorEndpointFixture, *wire.ComputerConnectorOpened) {
	t.Helper()
	s, store, endpoint, in := unopenedRenewalFixture(t, renewable)
	out := connectorOpen(t, s, "open", in)
	return s, store, endpoint, out
}

func unopenedRenewalFixture(t *testing.T, renewable bool) (*computerConnector, *renewalStoreFixture, *connectorEndpointFixture, wire.ComputerConnectorOpen) {
	t.Helper()
	s, j, _, endpoint, in := newConnectorFixture(t)
	a := j.approval.Clone()
	a.Capabilities = []authority.Capability{authority.List, authority.Read}
	a.ExpiresAt = j.clock.Now().Add(authority.TaskGrantLifetime)
	j.approval = a.Clone()
	j.PutApproval(a)
	s.root.known().Approval, s.root.known().Renewable = a.Clone(), renewable
	store := &renewalStoreFixture{settingsStoreFixture: j.settingsStoreFixture}
	s.root.store = store
	t.Cleanup(func() { _ = s.Shutdown() })
	return s, store, endpoint, in
}
