package settings

import "github.com/legrch/farol/apps/engine/modules/computer/domain"

// BindShell supplies this launch's diagnostic before the first desktop read.
// It changes neither the saved consent nor the permissions of any slot.
func (s *Capability) BindShell(reason domain.NativeRefusalReason) {
	if reason == "" {
		return
	}
	s.mu.lock()
	defer s.mu.unlock()
	s.shellRefusal = domain.ParseNativeRefusalReason(string(reason))
}
