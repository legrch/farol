//go:build darwin || linux

package boundary

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"syscall"
	"time"
)

// Silent is positive evidence that no server listens at the path: the socket is
// not there, or it is admitted and refuses a connection. Every other finding,
// and a connection that is neither made nor refused within the bound, says
// nothing.
func (s ControlSockets) Silent(ctx context.Context, path string, bound time.Duration) bool {
	found, err := s.Find(path)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	ctx, cancel := context.WithTimeout(ctx, bound)
	defer cancel()
	connection, err := (&net.Dialer{}).DialContext(ctx, "unix", found.Path)
	if err != nil {
		return errors.Is(err, syscall.ECONNREFUSED)
	}
	_ = connection.Close()
	return false
}
