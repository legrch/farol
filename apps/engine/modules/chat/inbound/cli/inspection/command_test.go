package inspection

import (
	"io"
	"time"
)

const build = "build-1"

func dependencies() Dependencies {
	return Dependencies{Now: time.Now}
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
