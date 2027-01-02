package container

import (
	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	archivesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/archive"
	conversationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/conversation"
	historysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/history"
	operationsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/operation"
	readsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	registrysvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/registry"
	retirementsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/retirement"
	sessionsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/session"
	tasksvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/task"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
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
)

// ArchiveCalls is the retired replies, where this launch has their owner.
func ArchiveCalls(archived *archivesvc.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { archiverpc.New(archived).Register(server) },
		Procedures: []string{
			chatv1connect.ArchiveServiceListProcedure,
			chatv1connect.ArchiveServiceReadProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(archived != nil, func() map[string]envelope.Method { return archiverpc.Methods(opened) })}
		},
	}
}

// HistoryCalls is the history of the chats, where this launch has their owner.
func HistoryCalls(kept *historysvc.Service) invocation.Group {
	transcript := historyrpc.Mapping{
		Binding:  turnrpc.Binding,
		Evidence: turnrpc.Evidence,
	}
	return invocation.Group{
		Register: func(server *connect.Server) { historyrpc.New(kept, transcript).Register(server) },
		Procedures: []string{
			chatv1connect.HistoryServiceListProcedure,
			chatv1connect.HistoryServiceResultProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(kept != nil, func() map[string]envelope.Method { return historyrpc.Methods(opened) })}
		},
	}
}

// OperationCalls is the ledger of the chat operations, where this launch has their owner.
func OperationCalls(ledger *operationsvc.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { operationrpc.New(ledger).Register(server) },
		Procedures: []string{
			chatv1connect.OperationServiceReadProcedure,
			chatv1connect.OperationServiceAcknowledgeProcedure,
			chatv1connect.OperationServiceRecoverProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(ledger != nil, func() map[string]envelope.Method { return operationrpc.Methods(opened) })}
		},
	}
}

// ConversationCalls is the stored chats, where this launch has their owner.
func ConversationCalls(stored *conversationsvc.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { conversationrpc.New(stored).Register(server) },
		Procedures: []string{
			chatv1connect.ConversationServiceRecoverProcedure,
			chatv1connect.ConversationServiceRemoveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(stored != nil, func() map[string]envelope.Method { return conversationrpc.Methods(opened) })}
		},
	}
}

// TaskCalls is the prepared tasks of a chat, where this launch has their owner.
func TaskCalls(prepared *tasksvc.Service) invocation.Group {
	tasks := taskrpc.Mapping{
		Record: operationrpc.Message,
		Saved:  conversationrpc.Message,
	}
	return invocation.Group{
		Register: func(server *connect.Server) { taskrpc.New(prepared, tasks).Register(server) },
		Procedures: []string{
			chatv1connect.TaskServiceRecoverProcedure,
			chatv1connect.TaskServiceCurrentProcedure,
			chatv1connect.TaskServicePrepareProcedure,
			chatv1connect.TaskServiceSubmitProcedure,
			chatv1connect.TaskServiceFinishProcedure,
			chatv1connect.TaskServiceCancelProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(prepared != nil, func() map[string]envelope.Method { return taskrpc.Methods(opened) })}
		},
	}
}

// RetirementCalls is the retirement of a chat, where this launch has their owner.
func RetirementCalls(retiring *retirementsvc.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { retirementrpc.New(retiring).Register(server) },
		Procedures: []string{
			chatv1connect.RetirementServicePrepareProcedure,
			chatv1connect.RetirementServiceAcknowledgeProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(retiring != nil, func() map[string]envelope.Method { return retirementrpc.Methods(opened) })}
		},
	}
}

// TurnCalls is the turns, where this launch has their owner.
func TurnCalls(running *turnsvc.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { turnrpc.New(running).Register(server) },
		Procedures: []string{
			chatv1connect.TurnServiceStartProcedure,
			chatv1connect.TurnServiceCreateProcedure,
			chatv1connect.TurnServiceObserveProcedure,
			chatv1connect.TurnServiceStateProcedure,
			chatv1connect.TurnServiceResultProcedure,
			chatv1connect.TurnServiceEventsProcedure,
			chatv1connect.TurnServiceAcknowledgeResultProcedure,
			chatv1connect.TurnServiceAcknowledgeFrameProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(running != nil, func() map[string]envelope.Method { return turnrpc.Methods(opened) })}
		},
	}
}

// ReadCalls is the reads that a chat asks the owner for, where this launch has their owner.
func ReadCalls(reading *readsvc.Service) invocation.Group {
	reads := readrpc.Mapping{
		Prepare:   taskrpc.PrepareRead,
		Submit:    taskrpc.SubmitRead,
		Configure: turnrpc.ConfigureRead,
		Started:   turnrpc.Started,
	}
	return invocation.Group{
		Register: func(server *connect.Server) {
			readrpc.New(readsvc.Submissions{Service: reading}, reads).Register(server)
		},
		Procedures: []string{
			chatv1connect.ReadServicePrepareProcedure,
			chatv1connect.ReadServiceApproveProcedure,
			chatv1connect.ReadServiceDiscardProcedure,
			chatv1connect.ReadServiceSubmitProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(reading != nil, func() map[string]envelope.Method { return readrpc.Methods(opened) })}
		},
	}
}

// BrowserCalls is the mailbox of the chat page, where this launch has their owner.
func BrowserCalls(mailbox clientport.Mailbox) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { browserrpc.New(mailbox).Register(server) },
		Procedures: []string{
			chatv1connect.BrowserServiceNextProcedure,
			chatv1connect.BrowserServiceReplyProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(mailbox != nil, func() map[string]envelope.Method { return browserrpc.Methods(opened, mailbox) })}
		},
	}
}

// SessionCalls is the calls of the fresh session, which only the launch of one opens.
func SessionCalls(fresh bool, attached *sessionsvc.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { sessionrpc.New(attached).Register(server) },
		Procedures: []string{
			chatv1connect.SessionServiceStatusProcedure,
			chatv1connect.SessionServiceCloseProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{
				envelope.When(fresh, func() map[string]envelope.Method { return sessionrpc.Methods(opened, attached) }),
			}
		},
	}
}

// RegistryCalls serves the live ChatGPT tabs and what is kept of their conversations, which
// every launch has.
func RegistryCalls(tabs *registrysvc.Service) invocation.Group {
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
