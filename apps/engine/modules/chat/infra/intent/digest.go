// Package intent provides the injected canonical intent digest, without IO.
package intent

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

type SHA256 struct{}

func (SHA256) Digest(input []byte) (string, error) {
	return digest.Of(input), nil
}
