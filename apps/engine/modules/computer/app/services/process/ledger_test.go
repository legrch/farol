package process

import (
	"errors"
	"testing"

	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

func TestAttemptProcessIsQualifiedRetainedState(t *testing.T) {
	open, closed := make(chan struct{}), make(chan struct{})
	close(closed)
	for name, tc := range map[string]struct {
		f             Fixture
		unknown, busy bool
	}{
		"no-collector":      {Fixture{}, true, false},
		"collecting":        {Fixture{CollectionDone: open}, false, true},
		"collected":         {Fixture{CollectionDone: closed}, false, false},
		"cancelling":        {Fixture{CollectionDone: closed, Cancelling: true}, false, true},
		"capturing":         {Fixture{CollectionDone: closed, Capturing: true}, false, true},
		"cancel-unknown":    {Fixture{CollectionDone: closed, CancelUnknown: true}, true, false},
		"collection-failed": {Fixture{CollectionDone: closed, CollectionErr: errors.New("lost")}, true, false},
		"lost-ack":          {Fixture{CollectionDone: closed, PublishAttempted: true}, true, false},
		"acknowledged":      {Fixture{CollectionDone: closed, PublishAttempted: true, Publication: "digest"}, false, false},
	} {
		if got := tc.f.Attempt().Process(); got.Unknown != tc.unknown || got.Busy != tc.busy {
			t.Fatal(name, got)
		}
	}
}

// The staging facts an attempt reports are its retained state, read as is.
func TestAttemptProcessStagingFacts(t *testing.T) {
	done := make(chan struct{})
	result := &TerminalResult{Intent: processdomain.Intent{Seal: Seal{Write: true}}, Observation: Observation{GroupCleanup: processdomain.CleanupConfirmed, DescendantCleanup: processdomain.CleanupUnverified}}
	got := Fixture{Result: result, Publication: "durable", CollectionDone: done, CancelUnknown: true, CollectionErr: errors.New("lost")}.Attempt().Process()
	if !got.Result || got.Service || !got.Published || !got.CollectionFailed || !got.CancelUnknown || !got.GroupConfirmed || got.DescendantConfirmed || !got.Write || got.Collection != (<-chan struct{})(done) || !got.Unknown {
		t.Fatal("staging facts misread", got)
	}
	got = Fixture{}.Attempt().Process()
	if got.Result || got.Published || got.GroupConfirmed || got.Write || got.Collection != nil || !got.Unknown {
		t.Fatal("empty attempt reported facts", got)
	}
}
