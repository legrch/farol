package browser

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/bridge"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/browser"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
)

func identityFromPort(v browser.RequestIdentity) bridge.Identity {
	return bridge.Identity{ProfileID: v.ProfileID, OwnerID: v.OwnerID, SessionID: v.SessionID, TaskID: v.TaskID, TurnID: v.TurnID, OperationID: v.OperationID, TurnGeneration: v.TurnGeneration}
}
func identityToPort(v bridge.Identity) browser.RequestIdentity {
	return browser.RequestIdentity{ProfileID: v.ProfileID, OwnerID: v.OwnerID, SessionID: v.SessionID, TaskID: v.TaskID, TurnID: v.TurnID, OperationID: v.OperationID, TurnGeneration: v.TurnGeneration}
}
func selectionFromPort(v selection.Selection) bridge.Selection {
	return bridge.Selection{Provider: v.Provider, Alias: v.Alias, AccountID: v.AccountID, ModelID: v.ModelID, Effort: v.Effort, Mode: v.Mode, ToolsEnabled: v.ToolsEnabled, ConnectorID: v.ConnectorID, ConnectorGrantID: v.ConnectorGrantID}
}
func selectionToPort(v bridge.Selection) selection.Selection {
	return selection.Selection{Provider: v.Provider, Alias: v.Alias, AccountID: v.AccountID, ModelID: v.ModelID, Effort: v.Effort, Mode: v.Mode, ToolsEnabled: v.ToolsEnabled, ConnectorID: v.ConnectorID, ConnectorGrantID: v.ConnectorGrantID}
}
func leaseFromPort(v browser.Lease) bridge.Lease {
	return bridge.Lease{Identity: identityFromPort(v.Identity), BackendGeneration: v.BackendGeneration, SlotOrdinal: v.SlotOrdinal, SlotGeneration: v.SlotGeneration}
}
func bindingFromPort(v browser.Binding) bridge.Binding {
	return bridge.Binding{ProviderState: string(v.ProviderState), Lease: leaseFromPort(v.Lease), ViewID: v.ViewID, ViewGeneration: v.ViewGeneration, DocumentGeneration: v.DocumentGeneration, ConversationID: v.ConversationID}
}
func resolutionFromPort(v selection.ModelResolution) bridge.Resolution {
	return bridge.Resolution{RequestedAlias: v.RequestedAlias, RequestedExecutor: v.RequestedExecutor, RequestedEffort: v.RequestedEffort, RequestedMode: v.RequestedMode, Resolved: selectionFromPort(v.Resolved), ConfigSHA256: v.ConfigSHA256, TranslationID: v.TranslationID}
}
func verificationFromPort(v browser.SendVerification) bridge.Verification {
	return bridge.Verification{Account: accountFromPort(v.Account), Binding: bindingFromPort(v.Binding), Pinned: selectionFromPort(v.Pinned), Required: requiredFromPort(v.Required), Observed: factsFromPort(v.Observed), PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, IntentDigest: v.IntentDigest, EvidenceID: v.EvidenceID}
}
func leaseToPort(v bridge.Lease) browser.Lease {
	return browser.Lease{Identity: identityToPort(v.Identity), BackendGeneration: v.BackendGeneration, SlotOrdinal: v.SlotOrdinal, SlotGeneration: v.SlotGeneration}
}
func bindingToPort(v bridge.Binding) browser.Binding {
	return browser.Binding{ProviderState: browser.ProviderState(v.ProviderState), Lease: leaseToPort(v.Lease), ViewID: v.ViewID, ViewGeneration: v.ViewGeneration, DocumentGeneration: v.DocumentGeneration, ConversationID: v.ConversationID}
}
func resolutionToPort(v bridge.Resolution) selection.ModelResolution {
	return selection.ModelResolution{RequestedAlias: v.RequestedAlias, RequestedExecutor: v.RequestedExecutor, RequestedEffort: v.RequestedEffort, RequestedMode: v.RequestedMode, Resolved: selectionToPort(v.Resolved), ConfigSHA256: v.ConfigSHA256, TranslationID: v.TranslationID}
}
func verificationToPort(v bridge.Verification) browser.SendVerification {
	return browser.SendVerification{Account: accountToPort(v.Account), Binding: bindingToPort(v.Binding), Pinned: selectionToPort(v.Pinned), Required: requiredToPort(v.Required), Observed: factsToPort(v.Observed), PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, IntentDigest: v.IntentDigest, EvidenceID: v.EvidenceID}
}
func targetFromPort(v conversation.Target) bridge.Target {
	return bridge.Target{Required: requiredFromPort(v.Required), Mode: string(v.Mode), ConversationID: v.ConversationID, PreviousUserTurnID: v.PreviousUserTurnID, PreviousReplyID: v.PreviousReplyID, Selection: selectionFromPort(v.Selection), Resolution: resolutionFromPort(v.Resolution)}
}

func requiredFromPort(v selection.RequiredControls) bridge.RequiredControls {
	return bridge.RequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}
func requiredToPort(v bridge.RequiredControls) selection.RequiredControls {
	return selection.RequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}
func factFromPort(v selection.ControlFact) bridge.ControlFact {
	return bridge.ControlFact{Value: v.Value, Literal: v.Literal, Source: string(v.Source)}
}
func factToPort(v bridge.ControlFact) selection.ControlFact {
	return selection.ControlFact{Value: v.Value, Literal: v.Literal, Source: selection.FactSource(v.Source)}
}
func factsFromPort(v selection.Facts) bridge.SelectionFacts {
	return bridge.SelectionFacts{Model: factFromPort(v.Model), Effort: factFromPort(v.Effort), Mode: factFromPort(v.Mode), Connector: factFromPort(v.Connector), ObservedAtMillis: v.ObservedAtMillis}
}
func factsToPort(v bridge.SelectionFacts) selection.Facts {
	return selection.Facts{Model: factToPort(v.Model), Effort: factToPort(v.Effort), Mode: factToPort(v.Mode), Connector: factToPort(v.Connector), ObservedAtMillis: v.ObservedAtMillis}
}

func accountFromPort(v approval.AccountObservation) bridge.AccountObservation {
	return bridge.AccountObservation{State: v.State, Source: v.Source, PrincipalKey: v.PrincipalKey, ObservedAtMillis: v.ObservedAtMillis, ExpiresAtMillis: v.ExpiresAtMillis}
}
func accountToPort(v bridge.AccountObservation) approval.AccountObservation {
	return approval.AccountObservation{State: v.State, Source: v.Source, PrincipalKey: v.PrincipalKey, ObservedAtMillis: v.ObservedAtMillis, ExpiresAtMillis: v.ExpiresAtMillis}
}
