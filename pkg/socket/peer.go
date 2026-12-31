//go:build darwin || linux

package socket

import (
	"net"
	"os"
)

func sameUser(connection *net.UnixConn) bool {
	return admittedPeer(connection, systemPeer)
}

// admittedPeer admits only a peer that peer names as the current user; a peer it
// cannot name is refused.
func admittedPeer(connection *net.UnixConn, peer func(fd int) (uint32, bool)) bool {
	raw, err := connection.SyscallConn()
	if err != nil {
		return false
	}
	accepted := false
	err = raw.Control(func(fd uintptr) {
		uid, ok := peer(int(fd))
		accepted = ok && uid == uint32(os.Getuid())
	})
	return err == nil && accepted
}

func (s *Listener) accept() {
	defer close(s.acceptDone)
	for {
		connection, err := s.listener.AcceptUnix()
		if err != nil {
			s.beginClose()
			return
		}
		s.mu.Lock()
		if s.closing || len(s.connections) >= 32 {
			s.mu.Unlock()
			_ = connection.Close()
			continue
		}
		s.connections[connection] = true
		s.workers.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.workers.Done()
			defer func() { _ = connection.Close(); s.mu.Lock(); delete(s.connections, connection); s.mu.Unlock() }()
			if !s.pathsCurrent() || !sameUser(connection) {
				return
			}
			_ = serveConnection(s.ctx, connection, s.config)
		}()
	}
}
