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
// task, Computer's read intents and the sender of the turns they become.
func readOnlyTask(previews *previewcap.Capability, ready *preparedcap.Capability, chat *ChatIngress, computer *ComputerIngress) *readsvc.Service {
	return readsvc.New(complete(readsvc.Deps{
		Previews: previews,
		Tasks:    ready,
		Models:   selectioncap.New(),
		Intents:  chatintentpeer.New(computerintentpeer.New(intentsvc.Previews{Service: computer.intents}), workspacepeer.New(computer.files).Read, envelope.NewID),
		Sender:   chat.Live,
		Clock:    systemclock.System{},
		IDs:      identityclient.New(envelope.NewID),
	}))
}

// savedChatOwner is the one owner of the saved ChatGPT conversation, over the same
// state directory and beside the ledger, and the service over it for the callers
// of the module. It reads nothing until the host asks.
func (r *container) savedChatOwner(directory string, previews *previewcap.Capability, book *ledgercap.Capability) (*conversationsvc.Service, *retainedcap.Capability, error) {
	records, err := conversationrepo.New(directory)
	if err != nil {
		return nil, nil, err
	}
	saved := retainedcap.New(complete(retainedcap.Deps{
		Gate:     &sync.Mutex{},
		Records:  records,
		Clock:    clockclient.Client{},
		Log:      log.Default(),
		Previews: previews,
		Shared:   book,
		Settings: chatconversationpeer.New(computerconversationpeer.New(r.computer().settings)),
	}))
	return conversationsvc.New(complete(conversationsvc.Deps{Saved: saved})), saved, nil
}

// preparedTask is the one owner of the prepared ChatGPT task, with its private
// copies in the state directory, and the service over it for the callers of the
// module. It touches nothing until the host asks.
func preparedTask(directory string, book *ledgercap.Capability, saved *retainedcap.Capability) (*tasksvc.Service, *preparedcap.Capability, error) {
	copies, err := stagingrepo.New(directory)
	if err != nil {
		return nil, nil, err
	}
	ready := preparedcap.New(complete(preparedcap.Deps{
		Gate:   &sync.Mutex{},
		Ledger: book,
		Saved:  saved,
		Files:  copies,
		Clock:  clockclient.Client{},
		Log:    log.Default(),
	}))
	return tasksvc.New(complete(tasksvc.Deps{Prepared: ready})), ready, nil
}

// chatOperations is the one owner of the ledger of one-shot ChatGPT operations,
// over the state directory, and the service over it for the callers of the
// module. It touches nothing until the host asks.
func chatOperations(directory, buildID string, area *settingscap.Capability) (*operationsvc.Service, *ledgercap.Capability, error) {
	records, err := operationrepo.New(directory)
	if err != nil {
		return nil, nil, err
	}
	held, err := leaseclient.NewAdmission(directory, buildID)
	if err != nil {
		return nil, nil, err
	}
	book := ledgercap.New(complete(ledgercap.Deps{
		Observations: chatobservationpeer.New(computerobservationpeer.New(area)),
		Gate:         &sync.Mutex{},
		Records:      records,
		Lease:        held,
		Clock:        clockclient.Client{},
		Log:          log.Default(),
	}))
	return operationsvc.New(complete(operationsvc.Deps{Ledger: book})), book, nil
}

// openOperations wires the ledger of one-shot ChatGPT operations and, beside it,
// the owners of the saved conversation, of the prepared task and of the read-only
// task. All act when asked.
func (r *container) openOperations(directory, buildID string) (err error) {
	var book *ledgercap.Capability
	r.chat().operations, book, err = chatOperations(directory, buildID, r.computer().settings)
	if err != nil {
		return err
	}
	// The saved conversation and the read-only task share this one preview.
	previews := previewcap.New(&sync.Mutex{})
	var saved *retainedcap.Capability
	r.chat().savedChat, saved, err = r.savedChatOwner(directory, previews, book)
	if err != nil {
		return err
	}
	var ready *preparedcap.Capability
	r.chat().prepared, ready, err = preparedTask(directory, book, saved)
	if err != nil {
		return err
	}
	r.chat().reads = readOnlyTask(previews, ready, r.chat().conversations, r.computer().ingress)
	return nil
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
