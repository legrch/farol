package operations

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestALookupWithoutAnAuthorityFindsNothing(t *testing.T) {
	s, _, _ := composed(t)
	l, _ := lasting(s)
	if status, stage, reason, err := l.Lookup(t.Context(), audit.LookupQuery{}, nil); err != nil || status != audit.Unavailable || stage != "" || reason != "" {
		t.Fatal(status, stage, reason, err)
	}
}
