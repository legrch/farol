package bind

import (
	"context"

	"connectrpc.com/connect/v2"
	authoritycap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/custody"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/fence"
	foldercap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/host"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/operations"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/session"
	"github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	tunnelcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/guide"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	authorityrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/authority"
	browserpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/browse"
	connectionrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connection"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	custodyrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/custody"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/folder"
	hostrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/host"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/launch"
	lifecyclerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	mutationrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/mutation"
	processrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/process"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	tunnelrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/workspace"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Support is the support report, where this launch has a publisher of it. claim
// spends the operation ID of a report.
func Support(server *evidence.Server, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   server.Register,
		Procedures: []string{computerv1connect.EvidenceServiceExportProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(server != nil, func() map[string]envelope.Method { return evidence.Methods(opened, claim) })}
		},
	}
}

// Settings is the settings document, where this launch has its owner. claim spends
// an effect's operation ID in the document's own set.
func Settings(area *settings.Capability, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { settingsrpc.New(area).Register(server) },
		Procedures: []string{
			computerv1connect.SettingsServiceChangeProcedure,
			computerv1connect.SettingsServicePublishProcedure,
			computerv1connect.SettingsServiceNextProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(area != nil, func() map[string]envelope.Method { return settingsrpc.Methods(opened, claim) })}
		},
	}
}

// Authority is the change of the Computer's authority and the holds that exclude
// one, where this launch has their owner. An answer carries what state reads; claim
// spends an effect's operation ID.
func Authority(change *authoritycap.Capability, holds *authority.Service, state func(context.Context) (*computerv1.SettingsState, error), claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { authorityrpc.New(change, holds, state).Register(server) },
		Procedures: []string{
			computerv1connect.AuthorityServiceChangeAuthorityProcedure,
			computerv1connect.AuthorityServiceHoldAuthorityProcedure,
			computerv1connect.AuthorityServiceReleaseAuthorityProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(change != nil && holds != nil, func() map[string]envelope.Method { return authorityrpc.Methods(opened, claim) })}
		},
	}
}

// Custody is the connector key, where this launch has its owner. Every answer carries what state reads; claim spends an effect's
// operation ID.
func Custody(keeper *custody.Capability, state func(context.Context) (*computerv1.SettingsState, error), claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { custodyrpc.New(keeper, state).Register(server) },
		Procedures: []string{
			computerv1connect.CustodyServiceConfigureProcedure,
			computerv1connect.CustodyServiceSettleProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(keeper != nil, func() map[string]envelope.Method { return custodyrpc.Methods(opened, claim) })}
		},
	}
}

// Folders are the owner's folder commands, where this launch has their owner.
// The answer of a command carries what state reads; claim spends an effect's
// operation ID.
func Folders(approved *foldercap.Capability, folders *folder.Service, state func(context.Context) (*computerv1.SettingsState, error), guided *guide.Service,
	claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { folderrpc.New(approved, folders, state, guided).Register(server) },
		Procedures: []string{
			computerv1connect.FolderServiceDiscardProcedure,
			computerv1connect.FolderServicePickProcedure,
			computerv1connect.FolderServiceCheckProcedure,
			computerv1connect.FolderServiceGuideProcedure,
			computerv1connect.FolderServiceObserveGuideProcedure,
			computerv1connect.FolderServiceListProcedure,
			computerv1connect.FolderServiceSearchProcedure,
			computerv1connect.FolderServicePrepareProcedure,
			computerv1connect.FolderServicePreviewProcedure,
			computerv1connect.FolderServiceCancelProcedure,
			computerv1connect.FolderServiceApplyProcedure,
			computerv1connect.FolderServiceObserveProcedure,
			computerv1connect.FolderServiceAcknowledgeProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{
				envelope.When(folders != nil, func() map[string]envelope.Method { return folderrpc.Methods(opened, claim) }),
				envelope.When(guided != nil, func() map[string]envelope.Method { return folderrpc.GuideMethods(opened, claim) }),
			}
		},
	}
}

// Connection is the connector's life, where this launch has its owner. An answer
// with the settings carries what state reads. The claim spends a command's
// operation ID. A desktop that is gone abandons what a start waits for.
func Connection(linked *connection.Capability, state func(context.Context) (*computerv1.SettingsState, error),
	claim func(string) error) invocation.Group {
	abandon := func() { linked.Abandon(context.Background()) }
	return invocation.Group{
		Register: func(server *connect.Server) { connectionrpc.New(linked, state).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectionServiceStartProcedure,
			computerv1connect.ConnectionServiceStopProcedure,
			computerv1connect.ConnectionServiceConnectProcedure,
			computerv1connect.ConnectionServiceSignalProcedure,
			computerv1connect.ConnectionServiceResumeProcedure,
			computerv1connect.ConnectionServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(linked != nil, func() map[string]envelope.Method { return connectionrpc.Methods(opened, claim, abandon) })}
		},
	}
}

// Browse is the owner's look into an approved folder. Every launch has it, and a
// root without a publication refuses each call.
func Browse(folders *browse.Service) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { browserpc.New(folders).Register(server) },
		Procedures: []string{computerv1connect.BrowseServiceListSettingsProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{browserpc.Methods(opened)}
		},
	}
}

// Host is the facts the desktop pushes, where this launch has their owner.
func Host(facts *host.Capability) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { hostrpc.New(facts).Register(server) },
		Procedures: []string{
			computerv1connect.HostServicePushProcedure,
			computerv1connect.HostServiceEnterProcedure,
			computerv1connect.HostServiceLeaveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(facts != nil, func() map[string]envelope.Method { return hostrpc.Methods(opened) })}
		},
	}
}

// Launch is what the desktop asks of the launch root, where this launch has one.
func Launch(lifetime *lifecycle.Capability, gate *fence.Capability) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { launch.New(lifetime, gate).Register(server) },
		Procedures: []string{
			computerv1connect.LaunchServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{launch.Methods(opened)}
		},
	}
}

// Tunnel is the connector's tunnel client as the desktop reads it. Every serve
// has it, one without a launch too.
func Tunnel(conduit *tunnel.Service, checker *tunnelcap.Capability) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { tunnelrpc.New(conduit, checker).Register(server) },
		Procedures: []string{
			computerv1connect.TunnelServiceProbeProcedure,
			computerv1connect.TunnelServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{tunnelrpc.Methods(opened)}
		},
	}
}

// OperationsLog opens the operations log for the connector, which carries it on
// the desktop's pipe and on those of the attached processes. Each kind has a
// registry of its own, for the same methods mean another thing there. A launch
// without a repository still has a log; log is never nil.
func OperationsLog(log *operations.Capability) (audit.Pipes, error) {
	desktop, err := openLog(audit.New(log, true),
		computerv1connect.AuditServiceAppendProcedure,
		computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceSnapshotProcedure,
		computerv1connect.AuditServiceNoticeProcedure,
		computerv1connect.AuditServiceFlushProcedure,
	)
	if err != nil {
		return audit.Pipes{}, err
	}
	attached, err := openLog(audit.New(log, false),
		computerv1connect.AuditServiceAppendProcedure,
		computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceLookupProcedure,
		computerv1connect.AuditServiceFlushProcedure,
	)
	return audit.Pipes{Owner: log, Desktop: desktop, Attached: attached}, err
}

func openLog(served *audit.Server, procedures ...string) (map[string]rpc.Method, error) {
	server := connect.NewServer()
	served.Register(server)
	return rpc.Bind(server, invocation.Name, procedures...)
}

// Connector is the session of the connector as the desktop observes it over
// whatever slot is current, in a launch that has a connector.
func Connector[A any](attached *session.Capability[A]) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { connector.New(attached, nil).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectorServiceHealthProcedure,
			computerv1connect.ConnectorServicePollingProcedure,
			computerv1connect.ConnectorServiceObserveVerificationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(attached != nil, func() map[string]envelope.Method { return connector.Methods(opened) })}
		},
	}
}

// SlotConnector opens the verification of one connector slot on a registry of its
// own, which lives as long as the slot.
func SlotConnector[A any](attached *session.Capability[A], slot session.SlotHandle) (map[string]envelope.Method, error) {
	return invocation.Open(invocation.Group{
		Register: func(server *connect.Server) { connector.New(attached, slot).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectorServiceObserveVerificationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{connector.Methods(opened)}
		},
	})
}

// Member opens the membership of one connection on a registry of its own, which
// lives as long as the connection.
func Member(membership lifecyclerpc.Membership) (map[string]envelope.Method, error) {
	return invocation.Open(invocation.Group{
		Register: func(server *connect.Server) { lifecyclerpc.New(membership).Register(server) },
		Procedures: []string{
			computerv1connect.MemberServiceJoinProcedure,
			computerv1connect.MemberServiceLeaveProcedure,
			computerv1connect.MemberServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{lifecyclerpc.Methods(opened)}
		},
	})
}

// Mutation is the writes of one connector slot.
func Mutation(owner func() *mutation.Service, slot capability.Slot, check func(context.Context, wire.Execution) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { mutationrpc.New(owner, slot, check).Register(server) },
		Procedures: []string{
			computerv1connect.MutationServiceWriteProcedure,
			computerv1connect.MutationServiceEditProcedure,
			computerv1connect.MutationServiceRemoveProcedure,
			computerv1connect.MutationServiceReadProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{mutationrpc.Methods(opened)}
		},
	}
}

// SlotMutation opens the writes of one slot on a registry of their own, which
// lives as long as the slot.
func SlotMutation(owner func() *mutation.Service, slot capability.Slot, check func(context.Context, wire.Execution) error) (map[string]envelope.Method, error) {
	return invocation.Open(Mutation(owner, slot, check))
}

// Process is the commands of one connector slot over its selected shell.
func Process(owner func() *process.Service, slot capability.Slot, check func(context.Context, wire.Execution) error, selected capability.ShellSelection) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { processrpc.New(owner, slot, check, selected).Register(server) },
		Procedures: []string{
			computerv1connect.ProcessServiceStartProcedure,
			computerv1connect.ProcessServiceReadProcedure,
			computerv1connect.ProcessServiceInputProcedure,
			computerv1connect.ProcessServiceListProcedure,
			computerv1connect.ProcessServiceCancelProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{processrpc.Methods(opened)}
		},
	}
}

// SlotProcess opens the commands of one slot on a registry of their own, which
// lives as long as the slot.
func SlotProcess(owner func() *process.Service, slot capability.Slot, check func(context.Context, wire.Execution) error, selected capability.ShellSelection) (map[string]envelope.Method, error) {
	return invocation.Open(Process(owner, slot, check, selected))
}

// TypedCalls builds the registry of the typed contracts, which has no
// listener, and opens the listed procedures for the desktop. A procedure that is
// registered and not listed here is served nowhere. An interceptor given to the
// server runs once around each call.
func TypedCalls() (workspace.Typed, error) {
	server := connect.NewServer()
	workspace.New().Register(server)
	opened, err := rpc.Bind(server, workspace.OuterName,
		computerv1connect.WorkspaceServiceReadProcedure,
		computerv1connect.WorkspaceServiceListProcedure,
		computerv1connect.WorkspaceServiceSearchProcedure,
		computerv1connect.WorkspaceServiceCatalogueProcedure,
		computerv1connect.WorkspaceServiceBootstrapProcedure,
	)
	if err != nil {
		return workspace.Typed{}, err
	}
	return workspace.Typed{Read: workspace.Read(opened), List: workspace.List(opened), Search: workspace.Search(opened),
		Catalogue: workspace.Catalogue(opened), Bootstrap: workspace.Bootstrap(opened)}, nil
}
