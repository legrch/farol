package browser

import (
	"github.com/legrch/farol/modules/chat/app/port"
	browserport "github.com/legrch/farol/modules/chat/app/port/browser"
)

func identityFromPort(v port.RequestIdentity) browserport.Identity {
	return browserport.Identity{ProfileID: v.ProfileID, OwnerID: v.OwnerID, SessionID: v.SessionID, TaskID: v.TaskID, TurnID: v.TurnID, OperationID: v.OperationID, TurnGeneration: v.TurnGeneration}
}
func identityToPort(v browserport.Identity) port.RequestIdentity {
	return port.RequestIdentity{ProfileID: v.ProfileID, OwnerID: v.OwnerID, SessionID: v.SessionID, TaskID: v.TaskID, TurnID: v.TurnID, OperationID: v.OperationID, TurnGeneration: v.TurnGeneration}
}
func selectionFromPort(v port.Selection) browserport.Selection {
	return browserport.Selection{Provider: v.Provider, Alias: v.Alias, AccountID: v.AccountID, ModelID: v.ModelID, Effort: v.Effort, Mode: v.Mode, ToolsEnabled: v.ToolsEnabled, ConnectorID: v.ConnectorID, ConnectorGrantID: v.ConnectorGrantID}
}
func selectionToPort(v browserport.Selection) port.Selection {
	return port.Selection{Provider: v.Provider, Alias: v.Alias, AccountID: v.AccountID, ModelID: v.ModelID, Effort: v.Effort, Mode: v.Mode, ToolsEnabled: v.ToolsEnabled, ConnectorID: v.ConnectorID, ConnectorGrantID: v.ConnectorGrantID}
}
func leaseFromPort(v port.BrowserLease) browserport.Lease {
	return browserport.Lease{Identity: identityFromPort(v.Identity), BackendGeneration: v.BackendGeneration, SlotOrdinal: v.SlotOrdinal, SlotGeneration: v.SlotGeneration}
}
func bindingFromPort(v port.BrowserBinding) browserport.Binding {
	return browserport.Binding{ProviderState: string(v.ProviderState), Lease: leaseFromPort(v.Lease), ViewID: v.ViewID, ViewGeneration: v.ViewGeneration, DocumentGeneration: v.DocumentGeneration, ConversationID: v.ConversationID}
}
func resolutionFromPort(v port.ModelResolution) browserport.Resolution {
	return browserport.Resolution{RequestedAlias: v.RequestedAlias, RequestedExecutor: v.RequestedExecutor, RequestedEffort: v.RequestedEffort, RequestedMode: v.RequestedMode, Resolved: selectionFromPort(v.Resolved), ConfigSHA256: v.ConfigSHA256, TranslationID: v.TranslationID}
}
func verificationFromPort(v port.SendVerification) browserport.Verification {
	return browserport.Verification{Account: accountFromPort(v.Account), Binding: bindingFromPort(v.Binding), Pinned: selectionFromPort(v.Pinned), Required: requiredFromPort(v.Required), Observed: factsFromPort(v.Observed), PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, IntentDigest: v.IntentDigest, EvidenceID: v.EvidenceID}
}
func leaseToPort(v browserport.Lease) port.BrowserLease {
	return port.BrowserLease{Identity: identityToPort(v.Identity), BackendGeneration: v.BackendGeneration, SlotOrdinal: v.SlotOrdinal, SlotGeneration: v.SlotGeneration}
}
func bindingToPort(v browserport.Binding) port.BrowserBinding {
	return port.BrowserBinding{ProviderState: port.ProviderState(v.ProviderState), Lease: leaseToPort(v.Lease), ViewID: v.ViewID, ViewGeneration: v.ViewGeneration, DocumentGeneration: v.DocumentGeneration, ConversationID: v.ConversationID}
}
func resolutionToPort(v browserport.Resolution) port.ModelResolution {
	return port.ModelResolution{RequestedAlias: v.RequestedAlias, RequestedExecutor: v.RequestedExecutor, RequestedEffort: v.RequestedEffort, RequestedMode: v.RequestedMode, Resolved: selectionToPort(v.Resolved), ConfigSHA256: v.ConfigSHA256, TranslationID: v.TranslationID}
}
func verificationToPort(v browserport.Verification) port.SendVerification {
	return port.SendVerification{Account: accountToPort(v.Account), Binding: bindingToPort(v.Binding), Pinned: selectionToPort(v.Pinned), Required: requiredToPort(v.Required), Observed: factsToPort(v.Observed), PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, IntentDigest: v.IntentDigest, EvidenceID: v.EvidenceID}
}
func targetFromPort(v port.ConversationTarget) browserport.Target {
	return browserport.Target{Required: requiredFromPort(v.Required), Mode: string(v.Mode), ConversationID: v.ConversationID, PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, Selection: selectionFromPort(v.Selection), Resolution: resolutionFromPort(v.Resolution)}
}

func requiredFromPort(v port.RequiredControls) browserport.RequiredControls {
	return browserport.RequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}
func requiredToPort(v browserport.RequiredControls) port.RequiredControls {
	return port.RequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}
func factFromPort(v port.ControlFact) browserport.ControlFact {
	return browserport.ControlFact{Value: v.Value, Literal: v.Literal, Source: string(v.Source)}
}
func factToPort(v browserport.ControlFact) port.ControlFact {
	return port.ControlFact{Value: v.Value, Literal: v.Literal, Source: port.FactSource(v.Source)}
}
func factsFromPort(v port.SelectionFacts) browserport.SelectionFacts {
	return browserport.SelectionFacts{Model: factFromPort(v.Model), Effort: factFromPort(v.Effort), Mode: factFromPort(v.Mode), Connector: factFromPort(v.Connector), ObservedAtMillis: v.ObservedAtMillis}
}
func factsToPort(v browserport.SelectionFacts) port.SelectionFacts {
	return port.SelectionFacts{Model: factToPort(v.Model), Effort: factToPort(v.Effort), Mode: factToPort(v.Mode), Connector: factToPort(v.Connector), ObservedAtMillis: v.ObservedAtMillis}
}

func accountFromPort(v port.AccountObservation) browserport.AccountObservation {
	return browserport.AccountObservation{State: v.State, Source: v.Source, PrincipalKey: v.PrincipalKey, ObservedAtMillis: v.ObservedAtMillis, ExpiresAtMillis: v.ExpiresAtMillis}
}
func accountToPort(v browserport.AccountObservation) port.AccountObservation {
	return port.AccountObservation{State: v.State, Source: v.Source, PrincipalKey: v.PrincipalKey, ObservedAtMillis: v.ObservedAtMillis, ExpiresAtMillis: v.ExpiresAtMillis}
}
