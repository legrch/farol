//go:build unix

package verification

import (
	"errors"
	"os"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
)

func TestSelfIsHowARecordNamesThisProcess(t *testing.T) {
	b := newBench(t, nil, "", "")
	if self, err := b.Self(t.Context()); err != nil || self != (delivery.Producer{PID: int64(os.Getpid()), Start: ownStart}) {
		t.Error(self, err)
	}
	b.readFail = errors.New("ps failed")
	if self, err := b.Self(t.Context()); err == nil {
		t.Error(self)
	}
}

func TestOnlyAnAbsentProcessHasEnded(t *testing.T) {
	b := newBench(t, nil, "", "")
	if b.Ended(t.Context(), 1) {
		t.Error("a process at work has ended")
	}
	b.children = client.ProcessObservation{Presence: client.ProcessAbsent}
	if !b.Ended(t.Context(), 1) || b.Ended(t.Context(), int64(os.Getpid())) {
		t.Error("an absent process has not ended, or this one has")
	}
	b.readFail = errors.New("ps failed")
	if b.Ended(t.Context(), 1) {
		t.Error("a table that was not read proves an end")
	}
}
