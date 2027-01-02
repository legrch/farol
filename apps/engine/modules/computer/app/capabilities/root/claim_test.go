package root

import (
	"errors"
	"slices"
	"testing"
)

func TestClaimConsumesTheOperationInTheClaimSet(t *testing.T) {
	refused := errors.New("claimed")
	var claimed []string
	d := newFixture(t).dependencies()
	d.Claim = consumeStub(func(operation string) error {
		if slices.Contains(claimed, operation) {
			return refused
		}
		claimed = append(claimed, operation)
		return nil
	})
	c := New(d)
	if err := c.Claim("open"); err != nil {
		t.Fatal(err)
	}
	if err := c.Claim("open"); err != refused || !slices.Equal(claimed, []string{"open"}) {
		t.Fatal("claim set skipped", err, claimed)
	}
}
