// Package bind lists the typed calls that are opened for the desktop, in one file
// for each module.
package bind

import (
	"connectrpc.com/connect/v2"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	archiveapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	savedapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	dispatchapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/dispatch"
	handoffapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	operationapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	readapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	registryapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	retirementapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	sessionapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	taskapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	turnapp "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
	archiverpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/archive"
	browserrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/browser"
	conversationrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/conversation"
	historyrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/history"
	operationrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/operation"
	readrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/read"
	registryrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/registry"
	retirementrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/retirement"
	sessionrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/session"
	taskrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/task"
	turnrpc "github.com/legrch/farol/apps/engine/modules/chat/inbound/rpc/turn"
	"github.com/legrch/farol/gen/chat/v1/chatv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// ChatServices are the chat services that this launch has. An absent one is nil
// and its calls are not opened.
type ChatServices struct {
	Archive    *archiveapp.Service
	History    *handoffapp.HistoryReader
	Operations *operationapp.Service
	Saved      *savedapp.Service
	Sender     *dispatchapp.Service
	Tasks      *taskapp.Service
	Retirement *retirementapp.Service
	Turns      *turnapp.Service
	Reads      *readapp.Service
	Browser    client.Mailbox
}

// Chat is the calls of services.
func Chat(services ChatServices) invocation.Group {
	tasks := taskrpc.Mapping{Record: operationrpc.Message, Saved: conversationrpc.Message}
	history := historyrpc.Mapping{Binding: turnrpc.Binding, Evidence: turnrpc.Evidence}
	reads := readrpc.Mapping{Prepare: taskrpc.PrepareRead, Submit: taskrpc.SubmitRead, Configure: turnrpc.ConfigureRead, Started: turnrpc.Started}
	return invocation.Group{
		Register: func(server *connect.Server) {
			archiverpc.New(services.Archive).Register(server)
			historyrpc.New(services.History, history).Register(server)
			operationrpc.New(services.Operations).Register(server)
			conversationrpc.New(services.Saved).Register(server)
			taskrpc.New(services.Tasks, tasks).Register(server)
			retirementrpc.New(services.Retirement).Register(server)
			turnrpc.New(services.Turns, services.Sender).Register(server)
			readrpc.New(readapp.Submissions{Service: services.Reads}, reads).Register(server)
			browserrpc.New(services.Browser).Register(server)
		},
		Procedures: []string{
			chatv1connect.ArchiveServiceListProcedure,
			chatv1connect.ArchiveServiceReadProcedure,
			chatv1connect.HistoryServiceListProcedure,
			chatv1connect.HistoryServiceResultProcedure,
			chatv1connect.OperationServiceReadProcedure,
			chatv1connect.OperationServiceAcknowledgeProcedure,
			chatv1connect.OperationServiceRecoverProcedure,
			chatv1connect.ConversationServiceRecoverProcedure,
			chatv1connect.ConversationServiceRemoveProcedure,
			chatv1connect.TaskServiceRecoverProcedure,
			chatv1connect.TaskServiceCurrentProcedure,
			chatv1connect.TaskServicePrepareProcedure,
			chatv1connect.TaskServiceSubmitProcedure,
			chatv1connect.TaskServiceFinishProcedure,
			chatv1connect.TaskServiceCancelProcedure,
			chatv1connect.RetirementServicePrepareProcedure,
			chatv1connect.RetirementServiceAcknowledgeProcedure,
			chatv1connect.TurnServiceStartProcedure,
			chatv1connect.TurnServiceCreateProcedure,
			chatv1connect.TurnServiceObserveProcedure,
			chatv1connect.TurnServiceStateProcedure,
			chatv1connect.TurnServiceResultProcedure,
			chatv1connect.TurnServiceEventsProcedure,
			chatv1connect.TurnServiceAcknowledgeResultProcedure,
			chatv1connect.TurnServiceAcknowledgeFrameProcedure,
			chatv1connect.ReadServicePrepareProcedure,
			chatv1connect.ReadServiceApproveProcedure,
			chatv1connect.ReadServiceDiscardProcedure,
			chatv1connect.ReadServiceSubmitProcedure,
			chatv1connect.BrowserServiceNextProcedure,
			chatv1connect.BrowserServiceReplyProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{
				envelope.When(services.Archive != nil, func() map[string]envelope.Method { return archiverpc.Methods(opened) }),
				envelope.When(services.History != nil, func() map[string]envelope.Method { return historyrpc.Methods(opened) }),
				envelope.When(services.Operations != nil, func() map[string]envelope.Method { return operationrpc.Methods(opened) }),
				envelope.When(services.Saved != nil, func() map[string]envelope.Method { return conversationrpc.Methods(opened) }),
				envelope.When(services.Tasks != nil, func() map[string]envelope.Method { return taskrpc.Methods(opened) }),
				envelope.When(services.Retirement != nil, func() map[string]envelope.Method { return retirementrpc.Methods(opened) }),
				envelope.When(services.Turns != nil && services.Sender != nil, func() map[string]envelope.Method { return turnrpc.Methods(opened) }),
				envelope.When(services.Reads != nil, func() map[string]envelope.Method { return readrpc.Methods(opened) }),
				envelope.When(services.Browser != nil, func() map[string]envelope.Method { return browserrpc.Methods(opened, services.Browser) }),
			}
		},
	}
}

// Session is the calls of the fresh session, which only the launch of one opens.
func Session(fresh bool, session *sessionapp.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { sessionrpc.New(session).Register(server) },
		Procedures: []string{
			chatv1connect.SessionServiceStatusProcedure,
			chatv1connect.SessionServiceCloseProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{
				envelope.When(fresh, func() map[string]envelope.Method { return sessionrpc.Methods(opened, session) }),
			}
		},
	}
}

// Registry serves the live ChatGPT tabs and what is kept of their conversations, which
// every launch has.
func Registry(tabs *registryapp.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { registryrpc.New(tabs).Register(server) },
		Procedures: []string{
			chatv1connect.RegistryServiceOpenProcedure, chatv1connect.RegistryServiceReadProcedure,
			chatv1connect.RegistryServiceAdmitProcedure, chatv1connect.RegistryServiceCancelProcedure,
			chatv1connect.RegistryServiceCancelledProcedure, chatv1connect.RegistryServiceObserveProcedure,
			chatv1connect.RegistryServiceEditProcedure, chatv1connect.RegistryServiceCloseProcedure,
			chatv1connect.RegistryServiceDrainProcedure, chatv1connect.RegistryServiceStepsProcedure,
			chatv1connect.RegistryServiceRecoverContextsProcedure, chatv1connect.RegistryServiceDeleteContextProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{registryrpc.Methods(opened)}
		},
	}
}
