package container

import (
	"log"
	"sync"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/ledger"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/prepared"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/preview"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/retained"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/clock"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/conversation"
	intentpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/intent"
	observationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/observation"
	conversationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/conversation"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/repos/staging"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	conversationapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
	intentapi "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/observation"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// readOnlyTask is the one owner of the read-only ChatGPT task: over the prepared
// task, Computer's read intents and the sender of the turns they become. A
// launch without a state directory has no prepared task, and so none.
func readOnlyTask(state func(func(string) error) error, previews *preview.Capability, ready *prepared.Capability, chat *ChatIngress, computer *ComputerIngress) (owned *read.Service, err error) {
	err = state(func(string) error {
		deps := read.Deps{
			Previews: previews, Tasks: ready, Models: selection.New(),
			Intents: intentpeer.New(intentapi.New(intent.Previews{Service: computer.intents}), workspace.ReadOver(computer.route.Selected), envelope.NewID),
			Sender:  chat.Live,
			Clock:   systemclock.System{}, NewID: envelope.NewID,
		}
		owned, err = read.New(deps)
		return err
	})
	return owned, err
}

// savedChatOwner is the one owner of the saved ChatGPT conversation, over the same
// state directory and beside the ledger, and the service over it for the callers
// of the module. It reads nothing until the host asks; a launch without a state
// directory has none, and its calls are refused.
func (r *container) savedChatOwner(state func(func(string) error) error, previews *preview.Capability, book *ledger.Capability) (owned *conversation.Service, saved *retained.Capability, err error) {
	err = state(func(directory string) error {
		records, err := conversationrepo.New(directory)
		if err != nil {
			return err
		}
		saved, err = retained.New(retained.Deps{
			Gate: &sync.Mutex{}, Records: records,
			Clock: clock.Client{}, Log: log.Default(),
			Previews: previews, Shared: book,
			Settings: conversationpeer.New(conversationapi.New(r.computer().settings)),
		})
		if err != nil {
			return err
		}
		owned, err = conversation.New(conversation.Deps{Saved: saved})
		return err
	})
	return owned, saved, err
}

// preparedTask is the one owner of the prepared ChatGPT task, with its private
// copies in the state directory, and the service over it for the callers of the
// module. It touches nothing until the host asks; a launch without a state
// directory has none, and its calls are refused.
func preparedTask(state func(func(string) error) error, book *ledger.Capability, saved *retained.Capability) (owned *task.Service, ready *prepared.Capability, err error) {
	err = state(func(directory string) error {
		copies, err := staging.New(directory)
		if err != nil {
			return err
		}
		ready, err = prepared.New(prepared.Deps{Gate: &sync.Mutex{}, Ledger: book, Saved: saved, Files: copies, Clock: clock.Client{}, Log: log.Default()})
		if err != nil {
			return err
		}
		owned, err = task.New(task.Deps{Prepared: ready})
		return err
	})
	return owned, ready, err
}

// chatOperations is the one owner of the ledger of one-shot ChatGPT operations,
// over the state directory, and the service over it for the callers of the
// module. It touches nothing until the host asks; a launch without a state
// directory has none, and its calls are refused.
func chatOperations(state func(func(string) error) error, buildID string, area *settings.Capability) (owned *operation.Service, book *ledger.Capability, err error) {
	err = state(func(directory string) error {
		records, err := operationrepo.New(directory)
		if err != nil {
			return err
		}
		held, err := lease.NewAdmission(directory, buildID)
		if err != nil {
			return err
		}
		book, err = ledger.New(ledger.Deps{
			SaveObservation: observationpeer.New(observation.New(area)).Save,
			Gate:            &sync.Mutex{}, Records: records, Lease: held, Clock: clock.Client{}, Log: log.Default(),
		})
		if err != nil {
			return err
		}
		owned, err = operation.New(operation.Deps{Ledger: book})
		return err
	})
	return owned, book, err
}

// openOperations wires the ledger of one-shot ChatGPT operations and, beside it,
// the owners of the saved conversation, of the prepared task and of the read-only
// task. All act when asked.
func (r *container) openOperations(state func(func(string) error) error, buildID string) (err error) {
	var book *ledger.Capability
	r.chat().operations, book, err = chatOperations(state, buildID, r.computer().settings)
	if err != nil {
		return err
	}
	// The saved conversation and the read-only task share this one preview.
	previews := preview.New(&sync.Mutex{})
	var saved *retained.Capability
	r.chat().savedChat, saved, err = r.savedChatOwner(state, previews, book)
	if err != nil {
		return err
	}
	var ready *prepared.Capability
	r.chat().prepared, ready, err = preparedTask(state, book, saved)
	if err != nil {
		return err
	}
	r.chat().reads, err = readOnlyTask(state, previews, ready, r.chat().conversations, r.computer().ingress)
	return err
}

// SupportCalls is the support report, where this launch has a publisher of it. claim
// spends the operation ID of a report.
func SupportCalls(server *evidence.Server, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   server.Register,
		Procedures: []string{computerv1connect.EvidenceServiceExportProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(server != nil, func() map[string]envelope.Method { return evidence.Methods(opened, claim) })}
		},
	}
}

// OperationsLog opens the operations log for the connector, which carries it on
// the desktop's pipe and on those of the attached processes. Each kind has a
// registry of its own, for the same methods mean another thing there. A launch
// without a repository still has a log; log is never nil.
func OperationsLog(owner *operations.Capability) (audit.Pipes, error) {
	desktop, err := openLog(audit.New(owner, true),
		computerv1connect.AuditServiceAppendProcedure,
		computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceSnapshotProcedure,
		computerv1connect.AuditServiceNoticeProcedure,
		computerv1connect.AuditServiceFlushProcedure,
	)
	if err != nil {
		return audit.Pipes{}, err
	}
	attached, err := openLog(audit.New(owner, false),
		computerv1connect.AuditServiceAppendProcedure,
		computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceLookupProcedure,
		computerv1connect.AuditServiceFlushProcedure,
	)
	return audit.Pipes{Owner: owner, Desktop: desktop, Attached: attached}, err
}

func openLog(served *audit.Server, procedures ...string) (map[string]rpc.Method, error) {
	server := connect.NewServer()
	served.Register(server)
	return rpc.Bind(server, invocation.Name, procedures...)
}
