package handofffixture_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/legrch/farol/tests/support/handofffixture"
)

func TestARunKeepsTheJournalOfTheOneBeforeIt(t *testing.T) {
	e := handofffixture.Start(t)
	before := e.Bytes()
	next := e.Restart()
	grant, err := next.Saved.Current(context.Background())
	if err != nil || grant.Origin != e.Grant.Origin || next.Codex != e.Codex || !bytes.Equal(before, next.Bytes()) {
		t.Fatal(grant, err)
	}
}
