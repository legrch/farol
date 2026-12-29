package turn

import (
	"context"
	"testing"
)

func (r *registry) counts(t *testing.T) CountResult {
	t.Helper()
	out, err := r.Count(context.Background(), CountQuery{})
	if err != nil {
		t.Fatal(err)
	}
	return *out
}
