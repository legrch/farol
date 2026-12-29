package execution

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// AdmitCatalogueQuery asks for the one lease of a workspace catalogue.
type AdmitCatalogueQuery struct{}

// AdmitCatalogueResult is the catalogue's private lease.
type AdmitCatalogueResult struct{ Lease *Lease }

// AdmitCatalogue permits observing an explicitly empty Computer approval without
// granting file access. Nonempty catalogues still require List. Both paths keep
// the same current-owner checks, immutable ceiling and fixed operation deadline.
func (s *Service) AdmitCatalogue(ctx context.Context, _ AdmitCatalogueQuery) (*AdmitCatalogueResult, error) {
	lease, err := s.admit(ctx, authority.List, true)
	if err != nil {
		return nil, err
	}
	return &AdmitCatalogueResult{Lease: lease}, nil
}
