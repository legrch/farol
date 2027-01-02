// Package conversation publishes the consumer facade for the actual Chat owner.
// DTOs are independent of app/domain, Desktop wire schemas and React components.
package conversation

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	capabilityport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

type Binding struct {
	ProfileID         string
	BackendGeneration string
	OwnerID           string
	SessionID         string
	TaskID            string
	TaskEpoch         uint64
	ParticipantID     string
	TurnID            string
	OperationID       string
	TurnGeneration    uint64
}
type Selection struct {
	Provider         string
	Alias            string
	AccountID        string
	ModelID          string
	Effort           string
	Mode             string
	ToolsEnabled     bool
	ConnectorID      string
	ConnectorGrantID string
}
type Input struct {
	Required   RequiredControls
	Binding    Binding
	Selection  Selection
	Resolution ModelResolution
	Prompt     string
}

// Failure is a refusal of the facade; its text is the code itself.
type Failure string

func (f Failure) Error() string {
	return string(f)
}

// Unavailable is what every operation answers for an owner's error that carries
// no code.
const Unavailable Failure = "CHAT_CONVERSATION_UNAVAILABLE"

func failure(err error) error {
	if err == nil {
		return nil
	}
	code := Unavailable
	var l domain.LifecycleCode
	var t domain.TurnCode
	var o domain.OutputCode
	var s domain.StreamCode
	switch {
	case errors.As(err, &l):
		code = Failure(l)
	case errors.As(err, &t):
		code = Failure(t)
	case errors.As(err, &o):
		code = Failure(o)
	case errors.As(err, &s):
		code = Failure(s)
	}
	return code
}

// conversations is what the facade asks of the lifecycle owner: the port of its
// read intents.
type conversations interface {
	capabilityport.ReadTurns
}

// Server is captured from trusted composition of one existing lifecycle owner.
// Handle is created only by successful source admission; IDs/URLs cannot forge it.
type Server struct {
	service conversations
}
type Handle struct {
	current capabilityport.StagedTurn
}

// New captures the owner. An absent owner, also a nil pointer in the port,
// refuses every operation itself.
func New(service conversations) *Server {
	return &Server{service: service}
}

func toInput(i Input) conversation.Input {
	return conversation.Input{
		Required:   toRequired(i.Required),
		Binding:    toBinding(i.Binding),
		Selection:  toSelection(i.Selection),
		Resolution: toResolution(i.Resolution),
		Prompt:     i.Prompt,
	}
}
func toBinding(b Binding) turn.TurnBinding {
	return turn.TurnBinding{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerID:           b.OwnerID,
		SessionID:         b.SessionID,
		TaskID:            b.TaskID,
		TaskEpoch:         b.TaskEpoch,
		ParticipantID:     b.ParticipantID,
		TurnID:            b.TurnID,
		OperationID:       b.OperationID,
		TurnGeneration:    b.TurnGeneration,
	}
}
func fromBinding(b turn.TurnBinding) Binding {
	return Binding{
		ProfileID:         b.ProfileID,
		BackendGeneration: b.BackendGeneration,
		OwnerID:           b.OwnerID,
		SessionID:         b.SessionID,
		TaskID:            b.TaskID,
		TaskEpoch:         b.TaskEpoch,
		ParticipantID:     b.ParticipantID,
		TurnID:            b.TurnID,
		OperationID:       b.OperationID,
		TurnGeneration:    b.TurnGeneration,
	}
}
func toSelection(s Selection) selection.Selection {
	return selection.Selection{
		Provider:         s.Provider,
		Alias:            s.Alias,
		AccountID:        s.AccountID,
		ModelID:          s.ModelID,
		Effort:           s.Effort,
		Mode:             s.Mode,
		ToolsEnabled:     s.ToolsEnabled,
		ConnectorID:      s.ConnectorID,
		ConnectorGrantID: s.ConnectorGrantID,
	}
}

// Busy is the Failure with which StageReadIntent and Confirm say that work in
// flight holds them off. Both answer it before they write or change anything.
const Busy = Failure(domain.ErrLifecycleBusy)

// Confirm queues a staged turn and holds Chat's writer until live answers: true
// publishes the turn, false cancels it before any preparation could reserve it.
// live must not call into Chat. A Busy error means nothing changed and
// Confirm may be repeated; every other error is unknown and it is not.
func (h *Handle) Confirm(ctx context.Context, live func() bool) error {
	if h == nil || h.current == nil {
		return failure(domain.ErrLifecycleInvalid)
	}
	return failure(h.current.Confirm(ctx, live))
}

type ModelResolution struct {
	RequestedAlias    string
	RequestedExecutor string
	RequestedEffort   string
	RequestedMode     string
	Resolved          Selection
	ConfigSHA256      string
	TranslationID     string
}

func toResolution(r ModelResolution) selection.ModelResolution {
	return selection.ModelResolution{
		RequestedAlias:    r.RequestedAlias,
		RequestedExecutor: r.RequestedExecutor,
		RequestedEffort:   r.RequestedEffort,
		RequestedMode:     r.RequestedMode,
		Resolved:          toSelection(r.Resolved),
		ConfigSHA256:      r.ConfigSHA256,
		TranslationID:     r.TranslationID,
	}
}

type RequiredControls struct {
	Model     bool
	Effort    bool
	Mode      bool
	Connector bool
}

func toRequired(v RequiredControls) selection.RequiredControls {
	return selection.RequiredControls{
		Model:     v.Model,
		Effort:    v.Effort,
		Mode:      v.Mode,
		Connector: v.Connector,
	}
}
