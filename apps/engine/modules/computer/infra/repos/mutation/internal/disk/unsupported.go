//go:build !darwin && !linux

package disk

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation/internal/fault"
)

// Disk has no directory here: OpenNative refuses, so none is ever made.
type Disk struct {
	held
}

type held interface {
	Check() error
	Read(string) ([]byte, error)
	Create(string, []byte) error
	Replace(string, []byte, []byte) error
	Close() error
}

// OpenNative refuses on a system that has no native adapter.
func OpenNative(context.Context, Root) (*Disk, error) {
	return nil, fault.NewFailure("WORKSPACE_MUTATION_STORE_UNSUPPORTED")
}
