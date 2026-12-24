package resume

import "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"

// Slot is the connector's one operation, as the other of the resume's holds.
type Slot struct{ Owner capability.StartSlot }

var _ capability.ResumeHold = Slot{}

// Held reports that an operation has the slot.
func (s Slot) Held() bool { return s.Owner.Busy() }

// Hold claims it without waiting.
func (s Slot) Hold() (func(), bool) { return s.Owner.Claim() }
