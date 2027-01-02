package container

import (
	"log"
	"sync"

	"github.com/legrch/netgex/rpc"

	ledgercap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/ledger"
	preparedcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/prepared"
	previewcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/preview"
	retainedcap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/retained"
	selectioncap "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	conversationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	operationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	clockclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/clock"
	identityclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/identity"
	leaseclient "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	chatconversationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/conversation"
	chatintentpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/intent"
	chatobservationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/observation"
	conversationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/conversation"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	stagingrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/staging"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	computerconversationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
	computerintentpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
	computerobservationpeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/observation"
	workspacepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

// readOnlyTask is the one owner of the read-only ChatGPT task: over the prepared
// task, Computer's read intents and the sender of the turns they become. A
// launch without a state directory has no prepared task, and so none.
func readOnlyTask(state func(func(string) error) error, previews *previewcap.Capability, ready *preparedcap.Capability, chat *ChatIngress, computer *ComputerIngress) (owned *readsvc.Service, err error) {
	err = state(func(string) error {
		deps := readsvc.Deps{
			Previews: previews,
			Tasks:    ready,
			Models:   selectioncap.New(),
			Intents:  chatintentpeer.New(computerintentpeer.New(intentsvc.Previews{Service: computer.intents}), workspacepeer.New(computer.files).Read, envelope.NewID),
			Sender:   chat.Live,
			Clock:    systemclock.System{},
			IDs:      identityclient.New(envelope.NewID),
		}
		owned, err = readsvc.New(deps)
		return err
	})
	return owned, err
}

// savedChatOwner is the one owner of the saved ChatGPT conversation, over the same
// state directory and beside the ledger, and the service over it for the callers
// of the module. It reads nothing until the host asks; a launch without a state
// directory has none, and its calls are refused.
func (r *container) savedChatOwner(state func(func(string) error) error, previews *previewcap.Capability, book *ledgercap.Capability) (owned *conversationsvc.Service, saved *retainedcap.Capability, err error) {
	err = state(func(directory string) error {
		records, err := conversationrepo.New(directory)
		if err != nil {
			return err
		}
		saved, err = retainedcap.New(retainedcap.Deps{
			Gate:     &sync.Mutex{},
			Records:  records,
			Clock:    clockclient.Client{},
			Log:      log.Default(),
			Previews: previews,
			Shared:   book,
			Settings: chatconversationpeer.New(computerconversationpeer.New(r.computer().settings)),
		})
		if err != nil {
			return err
		}
		owned, err = conversationsvc.New(conversationsvc.Deps{Saved: saved})
		return err
	})
	return owned, saved, err
}

// preparedTask is the one owner of the prepared ChatGPT task, with its private
// copies in the state directory, and the service over it for the callers of the
// module. It touches nothing until the host asks; a launch without a state
// directory has none, and its calls are refused.
func preparedTask(state func(func(string) error) error, book *ledgercap.Capability, saved *retainedcap.Capability) (owned *tasksvc.Service, ready *preparedcap.Capability, err error) {
	err = state(func(directory string) error {
		copies, err := stagingrepo.New(directory)
		if err != nil {
			return err
		}
		ready, err = preparedcap.New(preparedcap.Deps{
			Gate:   &sync.Mutex{},
			Ledger: book,
			Saved:  saved,
			Files:  copies,
			Clock:  clockclient.Client{},
			Log:    log.Default(),
		})
		if err != nil {
			return err
		}
		owned, err = tasksvc.New(tasksvc.Deps{Prepared: ready})
		return err
	})
	return owned, ready, err
}

// chatOperations is the one owner of the ledger of one-shot ChatGPT operations,
// over the state directory, and the service over it for the callers of the
// module. It touches nothing until the host asks; a launch without a state
// directory has none, and its calls are refused.
func chatOperations(state func(func(string) error) error, buildID string, area *settingscap.Capability) (owned *operationsvc.Service, book *ledgercap.Capability, err error) {
	err = state(func(directory string) error {
		records, err := operationrepo.New(directory)
		if err != nil {
			return err
		}
		held, err := leaseclient.NewAdmission(directory, buildID)
		if err != nil {
			return err
		}
		book, err = ledgercap.New(ledgercap.Deps{
			SaveObservation: chatobservationpeer.New(computerobservationpeer.New(area)).Save,
			Gate:            &sync.Mutex{},
			Records:         records,
			Lease:           held,
			Clock:           clockclient.Client{},
			Log:             log.Default(),
		})
		if err != nil {
			return err
		}
		owned, err = operationsvc.New(operationsvc.Deps{Ledger: book})
		return err
	})
	return owned, book, err
}

// openOperations wires the ledger of one-shot ChatGPT operations and, beside it,
// the owners of the saved conversation, of the prepared task and of the read-only
// task. All act when asked.
func (r *container) openOperations(state func(func(string) error) error, buildID string) (err error) {
	var book *ledgercap.Capability
	r.chat().operations, book, err = chatOperations(state, buildID, r.computer().settings)
	if err != nil {
		return err
	}
	// The saved conversation and the read-only task share this one preview.
	previews := previewcap.New(&sync.Mutex{})
	var saved *retainedcap.Capability
	r.chat().savedChat, saved, err = r.savedChatOwner(state, previews, book)
	if err != nil {
		return err
	}
	var ready *preparedcap.Capability
	r.chat().prepared, ready, err = preparedTask(state, book, saved)
	if err != nil {
		return err
	}
	r.chat().reads, err = readOnlyTask(state, previews, ready, r.chat().conversations, r.computer().ingress)
	return err
}

// SupportCalls is the support report, where this launch has a publisher of it. claim
// spends the operation ID of a report.
func SupportCalls(server *evidencerpc.Server, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   server.Register,
		Procedures: []string{computerv1connect.EvidenceServiceExportProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(server != nil, func() map[string]envelope.Method { return evidencerpc.Methods(opened, claim) })}
		},
	}
}
