package tunnel

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"

// fits is the code that refuses host, empty for the host of the owner there is and
// for any host before there is one. It builds nothing.
func (s *Service) fits(host Host) string {
	s.mutex.lock()
	defer s.mutex.unlock()
	switch {
	case s.shut:
		return withdrawn
	case s.owner != nil && s.host != host:
		return unusable
	}
	return ""
}

// use answers the owner of this host, and builds it for the first one. It is
// the owner the desktop's calls reach, so a backend never has two tunnels.
func (s *Service) use(host Host) (client.Tunnel, string) {
	s.mutex.lock()
	defer s.mutex.unlock()
	if s.shut {
		return nil, withdrawn
	}
	if s.owner == nil {
		owner, err := s.build(host, s.reported)
		if err != nil {
			return nil, unusable
		}
		s.owner, s.host = owner, host
	}
	if s.host != host {
		return nil, unusable
	}
	return s.owner, ""
}
