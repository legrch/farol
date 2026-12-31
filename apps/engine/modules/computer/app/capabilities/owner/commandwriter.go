package owner

import "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/command"

// CommandWriter is this owner as the commands of a connector write through it
// now. A nil owner has none.
func (o *Capability) CommandWriter() command.Writer {
	o = o.own()
	return command.WriterOf(o.Capability, o.Writes.Repository)
}
