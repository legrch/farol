package codex

import (
	domain "github.com/legrch/farol/apps/engine/modules/task/domain/codex"
)

// WithScratchIdentity names the directory the scratch owner qualified.
func (s AuthoritySnapshot) WithScratchIdentity(device, inode uint64) AuthoritySnapshot {
	return s.rebound(func(x *Selection) { x.ScratchDevice, x.ScratchInode = device, inode })
}

// WithServer names the server that listens at the selection's socket.
func (s AuthoritySnapshot) WithServer(server domain.ServerIdentity) AuthoritySnapshot {
	return s.rebound(func(x *Selection) { x.Server = server })
}

// WithRoute binds the host and private scratch of one current read.
func (s AuthoritySnapshot) WithRoute(hostID, scratch string) AuthoritySnapshot {
	return s.rebound(func(x *Selection) { x.Binding.HostID, x.ScratchRoot = hostID, scratch })
}

// Profile seals the selection and proofs of this snapshot.
func (s AuthoritySnapshot) Profile() ProfileSelection {
	return ProfileSelection{Selection: s.Selection, Followup: s.Followup, Interrupt: s.Interrupt, Message: s.Message, Measured: s.Measured}
}

// rebound changes the selection. A bound follow-up, interrupt or message witness
// covers the whole selection, so it moves with it; any other witness is left as
// it was for check to judge.
func (s AuthoritySnapshot) rebound(change func(*Selection)) AuthoritySnapshot {
	followup, interrupt := s.Followup.Selection == s.Selection, s.Interrupt.Selection == s.Selection
	message := s.Message.Selection == s.Selection
	change(&s.Selection)
	if followup {
		s.Followup.Selection = s.Selection
	}
	if interrupt {
		s.Interrupt.Selection = s.Selection
	}
	if message {
		s.Message.Selection = s.Selection
	}
	return s
}
