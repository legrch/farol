// Package conversation publishes the consumer facade for the actual Chat owner.
// DTOs are independent of app/domain, Desktop wire schemas and React components.
package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
	domainconversation "github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	domainlifecycle "github.com/legrch/farol/apps/engine/modules/chat/domain/lifecycle"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/output"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/stream"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Binding struct {
	ProfileID, BackendGeneration, OwnerID, SessionID, TaskID string
	TaskEpoch                                                uint64
	ParticipantID, TurnID, OperationID                       string
	TurnGeneration                                           uint64
}
type Selection struct {
	Provider, Alias, AccountID, ModelID, Effort string
	Mode                                        string
	ToolsEnabled                                bool
	ConnectorID, ConnectorGrantID               string
}
type Input struct {
	Required   RequiredControls
	Binding    Binding
	Selection  Selection
	Resolution ModelResolution
	Prompt     string
}
type Failure struct{ Code, Source, Retry string }

func (f *Failure) Error() string { return f.Code }
func failure(err error) error {
	if err == nil {
		return nil
	}
	code := "CHAT_CONVERSATION_UNAVAILABLE"
	var l domainlifecycle.Code
	var t turn.Code
	var o output.Code
	var s stream.Code
	switch {
	case errors.As(err, &l):
		code = string(l)
	case errors.As(err, &t):
		code = string(t)
	case errors.As(err, &o):
		code = string(o)
	case errors.As(err, &s):
		code = string(s)
	}
	return &Failure{Code: code, Source: "chat-conversation", Retry: "never"}
}

// conversations is what the facade asks of the lifecycle owner.
type conversations interface {
	Stage(context.Context, *lifecycle.Handle, domainconversation.Input, capability.SendAuthorization) (*lifecycle.Conversation, error)
	Admit(context.Context, turn.TurnBinding, string) (*lifecycle.Handle, error)
	Withdraw(context.Context, *lifecycle.Handle) error
}

// Facade is captured from trusted composition of one existing lifecycle owner.
// Handle is created only by successful source admission; IDs/URLs cannot forge it.
type Facade struct{ service conversations }
type Handle struct{ current *lifecycle.Conversation }

func New(service conversations) *Facade {
	// A nil service must stay absent so that every operation refuses it.
	if service == lifecycle.For(nil) {
		return &Facade{}
	}
	return &Facade{service: service}
}
func toInput(i Input) domainconversation.Input {
	return domainconversation.Input{Required: toRequired(i.Required), Binding: toBinding(i.Binding), Selection: toSelection(i.Selection), Resolution: toResolution(i.Resolution), Prompt: i.Prompt}
}
func toBinding(b Binding) turn.TurnBinding {
	return turn.TurnBinding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}
func fromBinding(b turn.TurnBinding) Binding {
	return Binding{ProfileID: b.ProfileID, BackendGeneration: b.BackendGeneration, OwnerID: b.OwnerID, SessionID: b.SessionID, TaskID: b.TaskID, TaskEpoch: b.TaskEpoch, ParticipantID: b.ParticipantID, TurnID: b.TurnID, OperationID: b.OperationID, TurnGeneration: b.TurnGeneration}
}
func toSelection(s Selection) selection.Selection {
	return selection.Selection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountID, ModelID: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorID, ConnectorGrantID: s.ConnectorGrantID}
}

// BusyCode is the Failure code with which StageReadIntent and Confirm say that
// work in flight holds them off. Both answer it before they write or change
// anything.
const BusyCode = string(domainlifecycle.Busy)

// Confirm queues a staged turn and holds Chat's writer until live answers: true
// publishes the turn, false cancels it before any preparation could reserve it.
// live must not call into Chat. A BusyCode error means nothing changed and
// Confirm may be repeated; every other error is unknown and it is not.
func (h *Handle) Confirm(ctx context.Context, live func() bool) error {
	if h == nil || h.current == nil {
		return failure(domainlifecycle.Invalid)
	}
	return failure(h.current.Confirm(ctx, live))
}

type ModelResolution struct {
	RequestedAlias, RequestedExecutor, RequestedEffort, RequestedMode string
	Resolved                                                          Selection
	ConfigSHA256, TranslationID                                       string
}

func toResolution(r ModelResolution) selection.ModelResolution {
	return selection.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: toSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}
}

type RequiredControls struct{ Model, Effort, Mode, Connector bool }

func toRequired(v RequiredControls) selection.RequiredControls {
	return selection.RequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}
