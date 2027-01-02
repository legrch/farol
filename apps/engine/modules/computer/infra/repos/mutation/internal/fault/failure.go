// Package fault names the refusals of the mutation journal.
package fault

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

var ErrExists = errors.New("mutation target already exists")

// Failure never carries a path or raw OS diagnostic. An unknown publication
// fences this retained writer; a different constructor is not recovery authority.
type Failure struct {
	Code  string
	Owner identity.Client `json:"-"`
}

func (e *Failure) Error() string { return e.Code }

// ForeignTo recognizes a valid record of the other kind at this exact key.
func (e *Failure) ForeignTo(caller identity.Client) bool {
	return e != nil && e.Owner.Valid() && e.Owner != caller
}

func NewFailure(code string) error {
	return &Failure{Code: code}
}

func SettledRefusal() error {
	return NewFailure("COMPUTER_MUTATION_STORE_NOT_SETTLED")
}

func Unavailable() error {
	return NewFailure("COMPUTER_MUTATION_STORE_UNAVAILABLE")
}

func Unknown() error {
	return NewFailure("WORKSPACE_MUTATION_OUTCOME_UNKNOWN")
}
