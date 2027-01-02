//go:build unix

package tunnel

import (
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/clients/tunnel/internal/executable"
)

// The check of the selected executable: its digest is read through the opened
// file, and file and name must be the same before and after. The check does not
// hold the file: what runs later is whatever the path names then.

// Programs names the tunnel clients that a host is given.
type Programs struct{}

var _ clientport.TunnelPrograms = Programs{}

// Named is the canonical path and the digest of the file at an absolute path.
func (Programs) Named(path string) (*tunnel.Executable, error) {
	if !executable.Absolute(path) {
		return nil, executable.ErrSelectionInvalid
	}
	canonical, fingerprint, err := executable.Pin(path)
	if err != nil {
		return nil, err
	}
	return &tunnel.Executable{
		Path:   canonical,
		SHA256: fingerprint,
	}, nil
}
