package inspection

import (
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/app/services/inspection"
	"github.com/legrch/farol/pkg/profile"
)

const build = "build-1"

// rules are the service's admission rules over a local identifier rule; the
// fixtures' identifiers are all valid, and an empty one is refused.
var rules = inspection.Rules{
	Valid:   func(p port.RecoveryProfile) bool { return profile.ValidBinding(profile.Binding(p)) },
	ValidID: func(id string) bool { return id != "" && strings.TrimSpace(id) == id },
	BuildID: build,
}

func dependencies() Dependencies {
	return Dependencies{Admissible: rules.Terminated, BuildID: build, Now: time.Now}
}

// writer records every Write call of a command's one output line and answers
// it as its observer would: exactly, short, vanished or after a delay.
type writer struct {
	writes [][]byte
	answer func(p []byte) (int, error)
}

func (w *writer) Write(p []byte) (int, error) {
	w.writes = append(w.writes, append([]byte(nil), p...))
	if w.answer == nil {
		return len(p), nil
	}
	return w.answer(p)
}

func TestPhysicalIsCanonicalDecimal(t *testing.T) {
	if got := physical(1, 18446744073709551615); got != (root{"1", "18446744073709551615"}) {
		t.Fatal(got)
	}
}
