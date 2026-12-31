package turn

import (
	"errors"
	"testing"
)

func TestARefusalSaysItsCodeAndKeepsItsCause(t *testing.T) {
	cause := errors.New("cause")
	var err error = &Refusal{Code: "code", Err: cause}
	if err.Error() != "code" || !errors.Is(err, cause) {
		t.Fatal(err)
	}
}
