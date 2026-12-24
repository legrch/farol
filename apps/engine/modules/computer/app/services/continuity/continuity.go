// Package continuity reads the protected original Go WAL without opening the
// ordinary approval gate. It is diagnostic-only and creates no authority.
package continuity

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
)

// ErrUnavailable is the closed failure for a custody that cannot be reported
// as one consistent status. It names no cause.
var ErrUnavailable = errors.New("computer continuity status unavailable")

// Service reports the continuity status over one custody.
type Service struct{ custody repo.ContinuityCustody }

// New builds the service over custody; a nil custody has nothing to read.
func New(custody repo.ContinuityCustody) (*Service, error) {
	if custody == nil {
		return nil, ErrUnavailable
	}
	return &Service{custody: custody}, nil
}
