package filesystem

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/filesystem/internal/scan"
)

// NewReaders gives the two file policies one shared search limit.
func NewReaders(home string) (legacy, root *Client, err error) {
	legacyRead, err := NewWithFilePolicy(home, authority.LegacyProtectedFiles)
	if err != nil {
		return nil, nil, err
	}
	rootRead, err := NewWithFilePolicy(home, authority.RootScopedFiles)
	if err != nil {
		return nil, nil, err
	}
	// One gate for both: an engine builds one set of policies.
	legacyRead.searches = scan.NewGate(scan.Places, authority.OrdinaryExecutionLifetime, scan.Least)
	rootRead.searches = legacyRead.searches
	return legacyRead, rootRead, nil
}
