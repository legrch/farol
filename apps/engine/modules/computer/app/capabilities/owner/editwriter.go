package owner

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/write"
)

// EditWriter is this owner as the edits of a connector of root write through it
// now: its ledger, whether it serves that root and its write owners. A nil owner
// has none of them.
func (o *Capability) EditWriter(root mutation.RootID) write.Writer {
	o = o.own()
	return write.WriterOf(o.Capability, o.Serves(root), o.engine(), o.Writes.Digester)
}
