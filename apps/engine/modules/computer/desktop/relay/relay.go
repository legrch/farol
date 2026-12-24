// Package relay is the Computer desktop adapter of the Chat relay: the read,
// write, edit, mutation observation and return of one relay call. It decodes,
// checks the wire shape, bounds and encodes; the owner decides and orders. Each
// action lives in its own file.
package relay

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	relaysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/relay"
	workspacect "github.com/legrch/farol/apps/engine/modules/computer/contracts/workspace"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/transport/desktop"
)

// Owner is the consumer-owned view of the relay owner.
type Owner interface {
	Read(context.Context, relaysvc.ReadCommand) (*relaysvc.ReadResult, error)
	Mutate(context.Context, relaysvc.MutateCommand) (*relaysvc.MutateResult, error)
	Observe(context.Context, relaysvc.ObserveQuery) (*relaysvc.ObserveResult, error)
	Acknowledge(context.Context, relaysvc.AcknowledgeCommand) (*relaysvc.AcknowledgeResult, error)
}

// Host is what the relay reads of the Chat host it is served to.
type Host struct {
	Facade bool
	Peer   wire.Context
	Owner  string
}

// Serves refuses a Chat host without its facade, or one of another backend or
// owner than the Computer root.
func (h Host) Serves(peer wire.Context, owner string) error {
	if !h.Facade || h.Peer != peer || h.Owner != owner {
		return workspacect.StoreUnavailable()
	}
	return nil
}

// Adapter serves the relay methods over one Owner for one host.
type Adapter struct {
	owner Owner
	peer  wire.Context
}

// New serves the methods over owner; peer is the context of their frames.
func New(owner Owner, peer wire.Context) *Adapter { return &Adapter{owner: owner, peer: peer} }

// Owner is the relay owner behind the adapter.
func (a *Adapter) Owner() Owner { return a.owner }

// Methods exposes the five relay operations. The write methods are registered
// for every composition; an owner without write owners refuses them.
func (a *Adapter) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"chat.computer.read":          a.reading(),
		"chat.computer.return":        a.returning(),
		"chat.computer.write":         a.writing(),
		"chat.computer.edit":          a.editing(),
		"chat.computer.mutation.read": a.observation(),
	}
}

// receipt maps a wire receipt to the value its owner compares.
func receipt(v wire.ChatComputerReceipt) capability.RelayReceipt {
	return capability.RelayReceipt{ReceiptID: v.ReceiptId, HandleID: v.HandleId, CallID: v.CallId, RelayBinding: v.RelayBinding, RequestSHA256: v.RequestSHA256, OutputSHA256: v.OutputSHA256, OutputBytes: v.OutputBytes}
}
