package inspection

import (
	"io"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

const build = "build-1"

// rules are the service's admission rules over a local identifier rule; the
// fixtures' identifiers are all valid, and an empty one is refused.
var rules = inspection.Rules{
	Valid:   func(p recovery.RecoveryProfile) bool { return profile.ValidBinding(profile.Binding(p)) },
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
	closed int
	// closing is the error Close returns.
	closing error
}

func (w *writer) Close() error {
	w.closed++
	return w.closing
}

func (w *writer) Write(p []byte) (int, error) {
	w.writes = append(w.writes, append([]byte(nil), p...))
	if w.answer == nil {
		return len(p), nil
	}
	return w.answer(p)
}

// confirmation is the host's side of one claimed confirmation channel. echo
// answers the read; without it the read fails.
type confirmation struct {
	claims, reads, closes int
	deadline              time.Time
	maximum               int64
	echo                  func() ([]byte, error)
}

func (c *confirmation) claim() (Confirmation, error) {
	c.claims++
	return c, nil
}
func (c *confirmation) Read(deadline time.Time, maximum int64) ([]byte, error) {
	c.reads++
	c.deadline, c.maximum = deadline, maximum
	if c.echo == nil {
		return nil, io.ErrUnexpectedEOF
	}
	return c.echo()
}
func (c *confirmation) Close() error { c.closes++; return nil }

func TestPhysicalIsCanonicalDecimal(t *testing.T) {
	if got := physical(1, 18446744073709551615); got != (root{"1", "18446744073709551615"}) {
		t.Fatal(got)
	}
}
