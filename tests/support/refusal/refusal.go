// Package refusal compares refusals of Computer in tests. Each call of the domain
// makes a new value, so identity says nothing and every field has to be equal.
package refusal

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Is says that err is want or carries a refusal with exactly the code, the source
// and the other facts of want.
func Is(err, want error) bool {
	if errors.Is(err, want) {
		return true
	}
	var got, expected *domain.WorkspaceFailure
	return errors.As(err, &got) && errors.As(want, &expected) && *got == *expected
}
