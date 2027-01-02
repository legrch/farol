package command

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestAttemptProcessIsQualifiedRetainedState(t *testing.T) {
	open, closed := make(chan struct{}), make(chan struct{})
	close(closed)
	for name, tc := range map[string]struct {
		f       staged
		unknown bool
		busy    bool
	}{
		"no-collector": {staged{}, true, false},
		"collecting":   {staged{CollectionDone: open}, false, true},
		"collected":    {staged{CollectionDone: closed}, false, false},
		"cancelling": {staged{
			CollectionDone: closed,
			Cancelling:     true,
		}, false, true},
		"capturing": {staged{
			CollectionDone: closed,
			Capturing:      true,
		}, false, true},
		"cancel-unknown": {staged{
			CollectionDone: closed,
			CancelUnknown:  true,
		}, true, false},
		"collection-failed": {staged{
			CollectionDone: closed,
			CollectionErr:  errors.New("lost"),
		}, true, false},
		"lost-ack": {staged{
			CollectionDone:   closed,
			PublishAttempted: true,
		}, true, false},
		"acknowledged": {staged{
			CollectionDone:   closed,
			PublishAttempted: true,
			Publication:      "digest",
		}, false, false},
	} {
		if got := tc.f.Attempt().Process(); got.Unknown != tc.unknown || got.Busy != tc.busy {
			t.Fatal(name, got)
		}
	}
}

// The facts an attempt reports are its retained state, read as is.
func TestAttemptProcessRetainedFacts(t *testing.T) {
	done := make(chan struct{})
	result := &process.Completion{
		Intent: process.Intent{Seal: process.Seal{Write: true}},
		Observation: process.Observation{
			GroupCleanup:      process.CleanupConfirmed,
			DescendantCleanup: process.CleanupUnverified,
		},
	}
	got := staged{
		Result:         result,
		Publication:    "durable",
		CollectionDone: done,
		CancelUnknown:  true,
		CollectionErr:  errors.New("lost"),
	}.Attempt().Process()
	if !got.Result || got.Service || !got.Published || !got.Unknown {
		t.Fatal("facts misread", got)
	}
	got = staged{}.Attempt().Process()
	if got.Result || got.Published || !got.Unknown {
		t.Fatal("empty attempt reported facts", got)
	}
}

// Attempt stages the client as it was at admission, even for
// fixtures that have already lost their slot.
func (f staged) Attempt() *Attempt {
	p := f.rawAttempt()
	p.client = f.Origin.Host.Client
	if f.Owner != nil {
		p.client = f.Owner.Host().Client
	}
	return p
}
