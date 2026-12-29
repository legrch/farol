package bind

import (
	"context"

	"connectrpc.com/connect/v2"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	auditsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/audit"
	authoritysvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/authority"
	browsesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/browse"
	checksvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/check"
	connectionapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	custodyapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/custody"
	fencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/fence"
	foldersvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/folder"
	hostapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
	lifecyclesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/lifecycle"
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
	selftestapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/selftest"
	sessionapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/session"
	settingsapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	tunnelapp "github.com/legrch/farol/apps/engine/modules/computer/app/services/tunnel"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector/wire"
	auditrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/audit"
	authorityrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/authority"
	browserpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/browse"
	checkrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/check"
	connectionrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connection"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	custodyrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/custody"
	evidencerpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/evidence"
	folderrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/folder"
	hostrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/host"
	launchrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/launch"
	memberrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/lifecycle"
	mutationrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/mutation"
	processrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/process"
	selftestrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/selftest"
	settingsrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/settings"
	tunnelrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/tunnel"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
	"github.com/legrch/netgex/rpc"
)

// Support is the support report, where this launch has a publisher of it. claim
// spends the operation ID of a report.
func Support(server *evidencerpc.Server, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register:   server.Register,
		Procedures: []string{computerv1connect.EvidenceServiceExportProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(server != nil, func() map[string]envelope.Method { return evidencerpc.Methods(opened, claim) })}
		},
	}
}

// Settings is the settings document, where this launch has its owner. claim spends
// an effect's operation ID in the document's own set.
func Settings(settings *settingsapp.Service, claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { settingsrpc.New(settings).Register(server) },
		Procedures: []string{
			computerv1connect.SettingsServiceChangeProcedure,
			computerv1connect.SettingsServicePublishProcedure,
			computerv1connect.SettingsServiceNextProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(settings != nil, func() map[string]envelope.Method { return settingsrpc.Methods(opened, claim) })}
		},
	}
}

// Authority is the change of the Computer's authority and the holds that exclude
// one, where this launch has their owner. An answer carries what state reads; claim
// spends an effect's operation ID.
func Authority(authority *authoritysvc.Service, state func(context.Context) (*computerv1.SettingsState, error), claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { authorityrpc.New(authority, state).Register(server) },
		Procedures: []string{
			computerv1connect.AuthorityServiceChangeAuthorityProcedure,
			computerv1connect.AuthorityServiceHoldAuthorityProcedure,
			computerv1connect.AuthorityServiceReleaseAuthorityProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(authority != nil, func() map[string]envelope.Method { return authorityrpc.Methods(opened, claim) })}
		},
	}
}

// Custody is the connector key and the app verification, where this launch has
// their owner. Every answer carries what state reads; claim spends an effect's
// operation ID.
func Custody(custody *custodyapp.Service, state func(context.Context) (*computerv1.SettingsState, error), claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { custodyrpc.New(custody, state).Register(server) },
		Procedures: []string{
			computerv1connect.CustodyServiceConfigureProcedure,
			computerv1connect.CustodyServiceBeginProcedure,
			computerv1connect.CustodyServiceClaimProcedure,
			computerv1connect.CustodyServiceClearProcedure,
			computerv1connect.CustodyServiceAttachProcedure,
			computerv1connect.CustodyServiceConfirmProcedure,
			computerv1connect.CustodyServiceSettleProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(custody != nil, func() map[string]envelope.Method { return custodyrpc.Methods(opened, claim) })}
		},
	}
}

// Folders are the owner's folder commands, where this launch has their owner.
// The answer of a command carries what state reads; claim spends an effect's
// operation ID.
func Folders(folders *foldersvc.Service, state func(context.Context) (*computerv1.SettingsState, error), admitted folderrpc.Admissions,
	claim func(string) error) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { folderrpc.New(folders, state, admitted).Register(server) },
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
				envelope.When(admitted.Guide != nil, func() map[string]envelope.Method { return folderrpc.GuideMethods(opened, claim) }),
			}
		},
	}
}

// Connection is the connector's life, where this launch has its owner. An answer
// with the settings carries what state reads; handedOff tells an update of the
// handed-off tasks, nil where the launch cannot; claim spends a command's
// operation ID. A desktop that is gone abandons what a start waits for.
func Connection(connection *connectionapp.Service, state func(context.Context) (*computerv1.SettingsState, error), handedOff func() string,
	claim func(string) error) invocation.Group {
	abandon := func() { _, _ = connection.Abandon(context.Background(), connectionapp.AbandonCommand{}) }
	return invocation.Group{
		Register: func(server *connect.Server) { connectionrpc.New(connection, state, handedOff).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectionServiceStartProcedure,
			computerv1connect.ConnectionServiceStopProcedure,
			computerv1connect.ConnectionServiceConnectProcedure,
			computerv1connect.ConnectionServiceSignalProcedure,
			computerv1connect.ConnectionServiceResumeProcedure,
			computerv1connect.ConnectionServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(connection != nil, func() map[string]envelope.Method { return connectionrpc.Methods(opened, claim, abandon) })}
		},
	}
}

// Check is the explicit connection check. A launch without its store has it all
// the same and refuses every request as store-unavailable.
func Check(owner *checksvc.Owner) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { checkrpc.ForOwner(owner).Register(server) },
		Procedures: []string{
			computerv1connect.CheckServiceClaimProcedure,
			computerv1connect.CheckServicePrepareProcedure,
			computerv1connect.CheckServiceAdvanceProcedure,
			computerv1connect.CheckServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{checkrpc.Methods(opened)}
		},
	}
}

// Browse is the owner's look into an approved folder. Every launch has it, and a
// root without a publication refuses each call.
func Browse(folders *browsesvc.Settings) invocation.Group {
	return invocation.Group{
		Register:   func(server *connect.Server) { browserpc.New(folders).Register(server) },
		Procedures: []string{computerv1connect.BrowseServiceListSettingsProcedure},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{browserpc.Methods(opened)}
		},
	}
}

// Host is the facts the desktop pushes, where this launch has their owner.
func Host(facts *hostapp.Service) invocation.Group {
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
func Launch(lifetime *lifecyclesvc.Service, fence *fencesvc.Service, held *fencesvc.Kept) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { launchrpc.New(lifetime, fence, held).Register(server) },
		Procedures: []string{
			computerv1connect.LaunchServiceObserveProcedure,
			computerv1connect.LaunchServiceDrainProcedure,
			computerv1connect.LaunchServiceReleaseProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(held != nil, func() map[string]envelope.Method { return launchrpc.Methods(opened) })}
		},
	}
}

// Tunnel is the connector's tunnel client as the desktop reads it. Every serve
// has it, one without a launch too.
func Tunnel(tunnel *tunnelapp.Service) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { tunnelrpc.New(tunnel).Register(server) },
		Procedures: []string{
			computerv1connect.TunnelServiceProbeProcedure,
			computerv1connect.TunnelServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{tunnelrpc.Methods(opened)}
		},
	}
}

// SelfTest is the connector's self-test, in a launch that has a connector. slot
// selects the connector's current slot for one request.
func SelfTest(served bool, slot func(context.Context) (*selftestapp.Slot, error)) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { selftestrpc.New(slot).Register(server) },
		Procedures: []string{
			computerv1connect.SelfTestServiceMarkerHistoryProcedure,
			computerv1connect.SelfTestServiceMarkerBeginProcedure,
			computerv1connect.SelfTestServiceHistoryProcedure,
			computerv1connect.SelfTestServiceReserveProcedure,
			computerv1connect.SelfTestServiceStartProcedure,
			computerv1connect.SelfTestServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(served, func() map[string]envelope.Method { return selftestrpc.Methods(opened) })}
		},
	}
}

// OperationsLog opens the operations log for the connector, which carries it on
// the desktop's pipe and on those of the attached processes. Each kind has a
// registry of its own, for the same methods mean another thing there. A launch
// without a repository still has a log; log is never nil.
func OperationsLog(log *auditsvc.Lifetime) (auditrpc.Pipes, error) {
	desktop, err := openLog(auditrpc.New(log, true),
		computerv1connect.AuditServiceAppendProcedure,
		computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceSnapshotProcedure,
		computerv1connect.AuditServiceNoticeProcedure,
		computerv1connect.AuditServiceFlushProcedure,
	)
	if err != nil {
		return auditrpc.Pipes{}, err
	}
	attached, err := openLog(auditrpc.New(log, false),
		computerv1connect.AuditServiceAppendProcedure,
		computerv1connect.AuditServiceLabelProcedure,
		computerv1connect.AuditServiceLookupProcedure,
		computerv1connect.AuditServiceFlushProcedure,
	)
	return auditrpc.Pipes{Owner: log, Desktop: desktop, Attached: attached}, err
}

func openLog(served *auditrpc.Server, procedures ...string) (map[string]rpc.Method, error) {
	server := connect.NewServer()
	served.Register(server)
	return rpc.Bind(server, invocation.Name, procedures...)
}

// Connector is the session of the connector as the desktop observes it over
// whatever slot is current, in a launch that has a connector.
func Connector[A any](session *sessionapp.Service[A]) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { connectorrpc.New(session, nil).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectorServiceHealthProcedure,
			computerv1connect.ConnectorServicePollingProcedure,
			computerv1connect.ConnectorServiceObserveVerificationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{envelope.When(session != nil, func() map[string]envelope.Method { return connectorrpc.Methods(opened) })}
		},
	}
}

// SlotConnector opens the verification of one connector slot on a registry of its
// own, which lives as long as the slot.
func SlotConnector[A any](session *sessionapp.Service[A], slot sessionapp.SlotHandle) (map[string]envelope.Method, error) {
	return invocation.Open(invocation.Group{
		Register: func(server *connect.Server) { connectorrpc.New(session, slot).Register(server) },
		Procedures: []string{
			computerv1connect.ConnectorServiceVerifyProcedure,
			computerv1connect.ConnectorServiceVerifyCatalogueProcedure,
			computerv1connect.ConnectorServiceObserveVerificationProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{connectorrpc.Methods(opened)}
		},
	})
}

// Member opens the membership of one connection on a registry of its own, which
// lives as long as the connection.
func Member(membership memberrpc.Membership) (map[string]envelope.Method, error) {
	return invocation.Open(invocation.Group{
		Register: func(server *connect.Server) { memberrpc.New(membership).Register(server) },
		Procedures: []string{
			computerv1connect.MemberServiceJoinProcedure,
			computerv1connect.MemberServiceLeaveProcedure,
			computerv1connect.MemberServiceObserveProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{memberrpc.Methods(opened)}
		},
	})
}

// Mutation is the writes of one connector slot.
func Mutation(owner func() *mutationsvc.Connector, slot capability.Slot, check func(context.Context, wire.Execution) error) invocation.Group {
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
func SlotMutation(owner func() *mutationsvc.Connector, slot capability.Slot, check func(context.Context, wire.Execution) error) (map[string]envelope.Method, error) {
	return invocation.Open(Mutation(owner, slot, check))
}

// Process is the commands of one connector slot over its selected shell.
func Process(owner func() *processsvc.Connector, slot capability.Slot, check func(context.Context, wire.Execution) error, selected capability.ShellSelection) invocation.Group {
	return invocation.Group{
		Register: func(server *connect.Server) { processrpc.New(owner, slot, check, selected).Register(server) },
		Procedures: []string{
			computerv1connect.ProcessServiceStartProcedure,
			computerv1connect.ProcessServiceReadProcedure,
			computerv1connect.ProcessServiceCancelProcedure,
		},
		Methods: func(opened map[string]rpc.Method) []map[string]envelope.Method {
			return []map[string]envelope.Method{processrpc.Methods(opened)}
		},
	}
}

// SlotProcess opens the commands of one slot on a registry of their own, which
// lives as long as the slot.
func SlotProcess(owner func() *processsvc.Connector, slot capability.Slot, check func(context.Context, wire.Execution) error, selected capability.ShellSelection) (map[string]envelope.Method, error) {
	return invocation.Open(Process(owner, slot, check, selected))
}
