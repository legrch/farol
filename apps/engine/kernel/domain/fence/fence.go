// Package fence holds a lifetime operation-ID set.
//
// A Fence remembers every identifier it ever accepted, for as long as the
// value lives: there is no eviction, no clock and no capacity bound. What was
// claimed stays refused for that whole lifetime, including after a lost reply
// or an outcome nobody knows. Each entry is only a fixed-size digest key, so it
// holds no payload. The key is the first 128 bits of the identifier's SHA-256.
// A collision, with probability near n squared over 2^129, can only refuse a
// fresh identifier as reused; it can never admit a repeated one.
//
// A Fence is not safe for concurrent use. Each consumer owns one instance and
// serialises calls with the lock that already guards the ledger it replaces.
package fence

import (
	"crypto/sha256"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/opaque"
)

// ErrInvalid reports an identifier that is not a valid opaque identifier.
var ErrInvalid = errors.New("fence_invalid")

// ErrReused reports an identifier that was already claimed in this lifetime.
var ErrReused = errors.New("fence_reused")

// Fence is the lifetime set of claimed operation identifiers.
type Fence struct {
	claimed map[key]struct{}
}

// key is the truncated SHA-256 of an identifier.
type key [16]byte

func keyOf(operation string) key {
	sum := sha256.Sum256([]byte(operation))
	return key(sum[:len(key{})])
}

// New returns an empty Fence.
func New() *Fence {
	return &Fence{claimed: make(map[key]struct{})}
}

// Claim records operation. It returns ErrInvalid for an invalid identifier and
// ErrReused when operation was claimed before. A refused claim changes nothing.
func (f *Fence) Claim(operation string) error {
	if !opaque.Valid(operation) {
		return ErrInvalid
	}
	k := keyOf(operation)
	if _, ok := f.claimed[k]; ok {
		return ErrReused
	}
	f.claimed[k] = struct{}{}
	return nil
}
