//go:build unix

package verification

import (
	"errors"
	"os"
	"testing"
	"time"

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

func TestAProducerHasEndedOnlyIfThatIsCertain(t *testing.T) {
	// The process that has the id now began at ten o'clock.
	started := time.Date(2026, time.November, 20, 10, 0, 0, 0, time.UTC)
	const day = 24 * time.Hour
	own := int64(os.Getpid())
	present := client.ProcessObservation{Presence: client.ProcessPresent, Start: ownStart}
	for name, row := range map[string]struct {
		seen    client.ProcessObservation
		pid     int64
		written time.Time
		zone    func() ([]byte, error)
		fail    error
		want    bool
	}{
		"there is none":                          {client.ProcessObservation{Presence: client.ProcessAbsent}, 1, started, fixed(0), nil, true},
		"one that began long after the record":   {present, 1, started.Add(-2 * day), fixed(0), nil, true},
		"one that began before the record":       {present, 1, started.Add(time.Minute), fixed(0), nil, false},
		"one that a zone could make later":       {present, 1, started.Add(-day), fixed(0), nil, false},
		"one whose start has no instant":         {present, 1, started.Add(-2 * day), func() ([]byte, error) { return nil, errors.New("no zone") }, nil, false},
		"a table that was not read":              {client.ProcessObservation{Presence: client.ProcessAbsent}, 1, started.Add(-2 * day), fixed(0), errors.New("ps failed"), false},
		"this process, whatever its start reads": {present, own, started.Add(-2 * day), fixed(0), nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t, nil, "", "")
			b.children, b.zone, b.readFail = row.seen, row.zone, row.fail
			if got := b.Ended(t.Context(), row.pid, row.written.UnixMilli()); got != row.want {
				t.Error(got)
			}
		})
	}
}

func TestAProcessIsGoneOnlyIfTheTableWasReadWithoutIt(t *testing.T) {
	b := newBench(t, nil, "", "")
	for name, row := range map[string]struct {
		seen client.ProcessObservation
		fail error
		want bool
	}{
		"there is none":      {client.ProcessObservation{Presence: client.ProcessAbsent}, nil, true},
		"one has the id":     {client.ProcessObservation{Presence: client.ProcessPresent, Start: ownStart}, nil, false},
		"the table was lost": {client.ProcessObservation{Presence: client.ProcessAbsent}, errors.New("ps failed"), false},
	} {
		b.children, b.readFail = row.seen, row.fail
		if got := b.Gone(t.Context(), 1); got != row.want {
			t.Errorf("%s: %v", name, got)
		}
	}
	if at, known := b.Booted(); !known || at <= 0 {
		t.Error(at, known)
	}
}
