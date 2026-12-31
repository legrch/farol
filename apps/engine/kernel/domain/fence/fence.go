// Package fence holds a lifetime operation-ID set.
//
// A Fence remembers every identifier it ever accepted, for as long as the
// value lives: there is no eviction, no clock and no capacity bound. Reuse of
// an identifier is refused for the whole lifetime, including after a lost
// reply, and an unknown outcome stays refused too. Each entry is a fixed-size
// digest key and one state byte, so a settled entry holds no payload. The key
// is the first 128 bits of the identifier's SHA-256. A collision, with
// probability near n squared over 2^129, can only refuse a fresh identifier as
// reused; it can never admit a repeated one.
//
// A Fence is not safe for concurrent use. Each consumer owns one instance and
// serialises calls with the lock that already guards the ledger it replaces.
package fence

import (
	"crypto/sha256"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/id"
)

// State is where one operation identifier stands.
type State uint8

const (
	// Absent means the identifier was never claimed.
	Absent State = iota
	// Pending means the identifier was claimed and has no outcome yet.
	Pending
	// Settled means the operation finished with a known outcome.
	Settled
	// Unknown means the outcome cannot be established. It never changes.
	Unknown
)

// ErrInvalid reports an identifier that is not a valid opaque identifier.
var ErrInvalid = errors.New("fence_invalid")

// ErrReused reports an identifier that was already claimed in this lifetime.
var ErrReused = errors.New("fence_reused")

// Fence is the lifetime set of claimed operation identifiers.
type Fence struct {
	states map[key]State
}

// key is the truncated SHA-256 of an identifier.
type key [16]byte

func keyOf(operation string) key {
	sum := sha256.Sum256([]byte(operation))
	return key(sum[:len(key{})])
}

// New returns an empty Fence.
func New() *Fence {
	return &Fence{states: make(map[key]State)}
}

// Claim records operation as Pending. It returns ErrInvalid for an invalid
// identifier and ErrReused when operation was claimed before, whatever its
// state. A refused claim changes nothing.
func (f *Fence) Claim(operation string) error {
	if !id.Valid(operation) {
		return ErrInvalid
	}
	k := keyOf(operation)
	if _, ok := f.states[k]; ok {
		return ErrReused
	}
	f.states[k] = Pending
	return nil
}

// Settle moves a Pending identifier to Settled. Any other identifier is left
// as it is: Absent stays Absent, and Settled or Unknown never change.
func (f *Fence) Settle(operation string) {
	f.move(operation, Settled)
}

// Unknown moves a Pending identifier to Unknown. Any other identifier is left
// as it is: Absent stays Absent, and Settled or Unknown never change.
func (f *Fence) Unknown(operation string) {
	f.move(operation, Unknown)
}

func (f *Fence) move(operation string, to State) {
	if !id.Valid(operation) {
		return
	}
	k := keyOf(operation)
	if f.states[k] == Pending {
		f.states[k] = to
	}
}

// State reports where operation stands. An invalid identifier is Absent.
func (f *Fence) State(operation string) State {
	if !id.Valid(operation) {
		return Absent
	}
	return f.states[keyOf(operation)]
}

// Len reports how many identifiers were ever claimed.
func (f *Fence) Len() int {
	return len(f.states)
}
