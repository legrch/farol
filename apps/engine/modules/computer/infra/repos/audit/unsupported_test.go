//go:build !darwin && !linux

package audit

import (
	"testing"
	"time"

	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
)

func TestNothingIsStoredHere(t *testing.T) {
	r := New(t.TempDir(), audit.Kept, time.Now)
	if r.Append(nil) == nil || r.Prune() == nil || !r.Read(repoport.ReadParams{Labels: nil}).Incomplete {
		t.Fatal("stored")
	}
}
