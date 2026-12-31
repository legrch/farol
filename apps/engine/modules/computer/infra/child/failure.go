//go:build darwin || linux

package child

import (
	"bytes"
	"io"
	"regexp"
	"sync"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
)

// ended is how a command of the connector ended.
func ended(status string, code *string) error {
	if status == "done" {
		return nil
	}
	kind, said := failure.Unknown, codeAnswer
	if status == "refused" {
		kind = failure.Refused
	}
	if code != nil {
		said = *code
	}
	return failure.New(kind, said)
}

// refused is the line serve leaves on its standard error where it will not
// serve, whose last word is the code.
var refused = regexp.MustCompile(`^farol backend: (?:.*: )?([A-Z][A-Z0-9]*(?:_[A-Z0-9]+)+|[a-z]+(?:_[a-z]+)+)(?: \([a-z-]+\))?$`)

// lineBound is how much of one line is kept to find a refusal in it.
const lineBound = 1024

// diagnostics passes the engine's standard error on as it comes and keeps the
// code of a refusal. A reader that is gone must not end the engine's writes, so
// every write is taken.
type diagnostics struct {
	out  io.Writer
	mu   sync.Mutex
	line []byte
	code string
}

func (d *diagnostics) Write(data []byte) (int, error) {
	if d.out != nil {
		_, _ = d.out.Write(data)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for rest := data; len(rest) > 0; {
		part, after, whole := bytes.Cut(rest, []byte{'\n'})
		d.line = append(d.line, part[:min(len(part), lineBound-len(d.line))]...)
		if whole {
			// A line that fills the bound was cut, and its end is not its code.
			if found := refused.FindSubmatch(d.line); found != nil && len(d.line) < lineBound {
				d.code = string(found[1])
			}
			d.line = d.line[:0]
		}
		rest = after
	}
	return len(data), nil
}

func (d *diagnostics) refusal() string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.code
}
