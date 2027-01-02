package desktop

import (
	"fmt"
	"io"
	"os"
	"sync"

	"github.com/legrch/farol/apps/engine/modules/release/domain/update"
)

type connection struct {
	Launch  func(string, []string, *os.File, *os.File, io.Writer, func()) update.Ended
	mu      sync.Mutex
	pending []byte
	write   func([]byte)
}

// TellNobody is the status of a launcher that has no desktop connection to tell.
func TellNobody(update.Status) {}

func (c *connection) Tell(status update.Status) {
	if !status.Valid() {
		return
	}
	line := []byte(fmt.Sprintf(`{"schema":"farol.desktop-update/1","state":"%s","version":"%s"}`+"\n", status.State, status.Version))
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.write == nil {
		c.pending = line
		return
	}
	c.write(line)
}

func (c *connection) connect(write func([]byte)) func() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.write = write
	if c.pending != nil {
		c.write(c.pending)
		c.pending = nil
	}
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.write = nil
	}
}
