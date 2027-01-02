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
	owner identity.Client
}

func (e *Failure) Error() string { return e.Code }

// ForeignTo recognizes a valid record of the other kind at this exact key.
func (e *Failure) ForeignTo(caller identity.Client) bool {
	return e != nil && e.owner.Valid() && e.owner != caller
}

func NewFailure(code string) error {
	return &Failure{Code: code}
}

// Foreign is the refusal of a record that owner holds and that does not read.
func Foreign(owner identity.Client) error {
	return &Failure{
		Code:  "WORKSPACE_MUTATION_STATE_CORRUPT",
		owner: owner,
	}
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
