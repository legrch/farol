package container

import (
	"log"
	"sync"

	chatledger "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/ledger"
	chatpreview "github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/preview"
	"github.com/legrch/farol/apps/engine/modules/chat/app/capabilities/selection"
	chatsaved "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	chatoperation "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	chattask "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	operationrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/operation"
	turnclock "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/clock"
	chatlease "github.com/legrch/farol/apps/engine/modules/chat/infra/clients/lease"
	conversationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/conversation"
	readintents "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/intent"
	observationpeer "github.com/legrch/farol/apps/engine/modules/chat/infra/peers/observation"
	savedrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/conversation"
	operationrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/operation"
	stagingrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/staging"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	intentsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/intent"
	conversationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/conversation"
	intentct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/intent"
	observationct "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/observation"
	workspacerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
)

// readOnlyTask is the one owner of the read-only ChatGPT task: over the prepared
// task, Computer's read intents and the sender of the turns they become. A
// launch without a state directory has no prepared task, and so none.
func readOnlyTask(state func(func(string) error) error, previews *chatpreview.Capability, prepared *chattask.Service, chat *ChatIngress, computer *ComputerIngress) (owned *chatread.Service, err error) {
	err = state(func(string) error {
		deps := chatread.Dependencies{
			Previews: previews, Models: selection.New(),
			Intents: readintents.New(intentct.New(intentsvc.Previews{Service: computer.intents}), workspacerpc.ReadOver(computer.route.Selected), envelope.NewID),
			Clock:   systemclock.System{}, NewID: envelope.NewID,
		}
		operationrpc.ConnectRead(&deps, prepared, chat.Service)
		owned, err = chatread.New(deps)
		return err
	})
	return owned, err
}

// savedChatOwner is the one owner of the saved ChatGPT conversation, over the same
// state directory and beside the ledger. It reads nothing until the host asks; a
// launch without a state directory has none, and its calls are refused.
func (r *container) savedChatOwner(state func(func(string) error) error, previews *chatpreview.Capability, ledger *chatledger.Capability) (owned *chatsaved.Service, err error) {
	err = state(func(directory string) error {
		records, err := savedrepo.New(directory)
		if err != nil {
			return err
		}
		deps := chatsaved.Dependencies{
			Gate: &sync.Mutex{}, Records: records,
			Clock: turnclock.System{}, Log: log.Default(),
			Previews: previews, Shared: ledger,
			Settings: conversationpeer.New(conversationct.New(r.computer().settings)),
		}
		owned, err = chatsaved.New(deps)
		return err
	})
	return owned, err
}

// preparedTask is the one owner of the prepared ChatGPT task, with its private
// copies in the state directory. It touches nothing until the host asks; a
// launch without a state directory has none, and its calls are refused.
func preparedTask(state func(func(string) error) error, ledger *chatledger.Capability, saved *chatsaved.Service) (owned *chattask.Service, err error) {
	err = state(func(directory string) error {
		copies, err := stagingrepo.New(directory)
		if err != nil {
			return err
		}
		deps := chattask.Dependencies{Gate: &sync.Mutex{}, Ledger: ledger, Files: copies, Clock: turnclock.System{}, Log: log.Default()}
		operationrpc.ConnectTask(&deps, saved)
		owned, err = chattask.New(deps)
		return err
	})
	return owned, err
}

// chatOperations is the one owner of the ledger of one-shot ChatGPT operations,
// over the state directory, and the service over it for the callers of the
// module. It touches nothing until the host asks; a launch without a state
// directory has none, and its calls are refused.
func chatOperations(state func(func(string) error) error, buildID string, settings *settingscap.Capability) (owned *chatoperation.Service, ledger *chatledger.Capability, err error) {
	err = state(func(directory string) error {
		records, err := operationrepo.New(directory)
		if err != nil {
			return err
		}
		held, err := chatlease.NewAdmission(directory, buildID)
		if err != nil {
			return err
		}
		ledger, err = chatledger.New(chatledger.Dependencies{
			SaveObservation: observationpeer.New(observationct.New(settings)).Save,
			Gate:            &sync.Mutex{}, Records: records, Lease: held, Clock: turnclock.System{}, Log: log.Default(),
		})
		if err != nil {
			return err
		}
		owned, err = chatoperation.New(chatoperation.Dependencies{Ledger: ledger})
		return err
	})
	return owned, ledger, err
}

// openOperations wires the ledger of one-shot ChatGPT operations and, beside it,
// the owners of the saved conversation, of the prepared task and of the read-only
// task. All act when asked.
func (r *container) openOperations(state func(func(string) error) error, buildID string) (err error) {
	var ledger *chatledger.Capability
	r.chat().operations, ledger, err = chatOperations(state, buildID, r.computer().settings)
	if err != nil {
		return err
	}
	// The saved conversation and the read-only task share this one preview.
	previews := chatpreview.New(&sync.Mutex{})
	r.chat().savedChat, err = r.savedChatOwner(state, previews, ledger)
	if err != nil {
		return err
	}
	r.chat().prepared, err = preparedTask(state, ledger, r.chat().savedChat)
	if err != nil {
		return err
	}
	r.chat().reads, err = readOnlyTask(state, previews, r.chat().prepared, r.chat().conversations, r.computer().ingress)
	return err
}
