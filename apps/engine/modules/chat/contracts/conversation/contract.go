// Package conversation publishes the consumer facade for the actual Chat owner.
// DTOs are independent of app/domain, Desktop wire schemas and React components.
package conversation

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/lifecycle"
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
type Prepared struct {
	ProviderState                      string
	Binding                            Binding
	SlotOrdinal                        uint8
	SlotGeneration                     uint64
	ViewID                             string
	ViewGeneration, DocumentGeneration uint64
	ConversationID                     string
}
type State struct {
	Binding              Binding
	ConversationID       string
	Requested            Selection
	Evidence             SelectionEvidence
	Prepared             bool
	Phase                string
	HasResult            bool
	DeliveryAcknowledged bool
	LifecycleSettled     bool
	Released             bool
	// FollowReady is an observation, never admission or future Send authority.
	FollowReady bool
}
type Result struct {
	Binding                                       Binding
	ConversationID, UserTurnID, ReplyID, ResultID string
	Requested                                     Selection
	Observed                                      SelectionFacts
	Evidence                                      SelectionEvidence
	Phase, Outcome, Code                          string
	Text                                          string
	Complete, Acknowledged                        bool
}

// JSON is transient authorized model output. A consumer must drain/ACK frames
// separately from the initiating client's terminal delivery acknowledgement.
type Frame struct {
	Sequence uint64
	Type     string
	JSON     []byte
}
type Failure struct{ Code, Source, Retry string }

func (f *Failure) Error() string { return f.Code }
func failure(err error) error {
	if err == nil {
		return nil
	}
	code := "CHAT_CONVERSATION_UNAVAILABLE"
	var l lifecycle.Code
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
	CreateConversation(context.Context, lifecycle.CreateConversationCommand) (*lifecycle.CreateConversationResult, error)
	FollowConversation(context.Context, lifecycle.FollowConversationCommand) (*lifecycle.FollowConversationResult, error)
	PrepareNext(context.Context, lifecycle.PrepareNextCommand) (*lifecycle.PrepareNextResult, error)
	PreparedOwner(context.Context, lifecycle.PreparedOwnerQuery) (*lifecycle.PreparedOwnerResult, error)
	CreateConversationAuthorized(context.Context, lifecycle.CreateConversationAuthorizedCommand) (*lifecycle.CreateConversationAuthorizedResult, error)
	StageConversation(context.Context, lifecycle.StageConversationCommand) (*lifecycle.StageConversationResult, error)
	ContinueConversation(context.Context, lifecycle.ContinueConversationCommand) (*lifecycle.ContinueConversationResult, error)
	Admit(context.Context, lifecycle.AdmitCommand) (*lifecycle.AdmitResult, error)
	PromoteConversation(context.Context, lifecycle.PromoteConversationCommand) (*lifecycle.PromoteConversationResult, error)
	WithdrawReadIntent(context.Context, lifecycle.WithdrawReadIntentCommand) (*lifecycle.WithdrawReadIntentResult, error)
}

// Facade is captured from trusted composition of one existing lifecycle owner.
// Handle is created only by successful source admission; IDs/URLs cannot forge it.
type Facade struct{ service conversations }
type Handle struct {
	facade  *Facade
	current *lifecycle.Conversation
}

func New(service conversations) *Facade {
	// A nil service must stay absent so that every operation refuses it.
	if service == (*lifecycle.Service)(nil) {
		return &Facade{}
	}
	return &Facade{service: service}
}
func (f *Facade) Create(ctx context.Context, input Input) (*Handle, error) {
	if f == nil || f.service == nil {
		return nil, failure(lifecycle.Invalid)
	}
	created, err := f.service.CreateConversation(ctx, lifecycle.CreateConversationCommand{Input: toInput(input)})
	if created == nil {
		return nil, failure(err)
	}
	return &Handle{facade: f, current: created.Conversation}, failure(err)
}
func (f *Facade) Follow(ctx context.Context, previous *Handle, input Input) (*Handle, error) {
	if f == nil || f.service == nil || previous == nil || previous.facade != f || previous.current == nil {
		return nil, failure(lifecycle.Invalid)
	}
	followed, err := f.service.FollowConversation(ctx, lifecycle.FollowConversationCommand{Previous: previous.current, Input: toInput(input)})
	if followed == nil {
		return nil, failure(err)
	}
	return &Handle{facade: f, current: followed.Conversation}, failure(err)
}

// PrepareNext prepares the oldest queued turn. With an UnavailableCode error the
// result names, by its Binding alone, the turn that ended because no browser was
// given its preparation.
func (f *Facade) PrepareNext(ctx context.Context, deadline uint64) (*Prepared, error) {
	if f == nil || f.service == nil {
		return nil, failure(lifecycle.Invalid)
	}
	prepared, err := f.service.PrepareNext(ctx, lifecycle.PrepareNextCommand{DeadlineMillis: deadline})
	if err != nil {
		if prepared != nil {
			return &Prepared{Binding: fromBinding(prepared.Withdrawn)}, failure(err)
		}
		return nil, failure(err)
	}
	b := prepared.Binding
	owner, err := f.service.PreparedOwner(ctx, lifecycle.PreparedOwnerQuery{Binding: b})
	if err != nil {
		return nil, failure(err)
	}
	return &Prepared{ProviderState: string(b.ProviderState), Binding: fromBinding(owner.Binding), SlotOrdinal: b.Lease.SlotOrdinal, SlotGeneration: b.Lease.SlotGeneration, ViewID: b.ViewID, ViewGeneration: b.ViewGeneration, DocumentGeneration: b.DocumentGeneration, ConversationID: b.ConversationID}, nil
}
func (h *Handle) Send(ctx context.Context, deadline uint64) error {
	if h == nil || h.current == nil {
		return failure(lifecycle.Invalid)
	}
	return failure(h.current.Send(ctx, deadline))
}
func (h *Handle) Observe(ctx context.Context, deadline uint64) error {
	if h == nil || h.current == nil {
		return failure(lifecycle.Invalid)
	}
	return failure(h.current.Observe(ctx, deadline))
}
func (h *Handle) Result(ctx context.Context) (*Result, error) {
	if h == nil || h.current == nil {
		return nil, failure(lifecycle.Invalid)
	}
	r, err := h.current.Result(ctx)
	if err != nil {
		return nil, failure(err)
	}
	return &Result{Binding: fromBinding(r.Binding), ConversationID: r.ProviderConversationID, UserTurnID: r.ProviderUserTurnID, ReplyID: r.ProviderReplyID, ResultID: r.ResultID, Requested: fromSelection(r.Requested), Observed: fromFacts(r.Observed), Text: r.Text, Evidence: fromEvidence(r.Evidence), Phase: r.Phase, Outcome: r.Outcome, Code: r.Code, Complete: r.Complete, Acknowledged: r.Acknowledged}, nil
}
func (h *Handle) WithState(ctx context.Context, inspect func(State) error) error {
	if h == nil || h.current == nil || inspect == nil {
		return failure(lifecycle.Invalid)
	}
	var inspected error
	err := h.current.WithConversation(ctx, func(s capability.ConversationState) error {
		inspected = inspect(State{Binding: fromBinding(s.Binding), ConversationID: s.ProviderConversationID, Requested: fromSelection(s.Requested), Evidence: fromEvidence(s.Evidence), Prepared: s.Prepared, Phase: s.Phase, HasResult: s.HasResult, DeliveryAcknowledged: s.DeliveryAcknowledged, LifecycleSettled: s.LifecycleSettled, Released: s.Released, FollowReady: s.FollowReady})
		return inspected
	})
	if inspected != nil {
		return inspected
	}
	return failure(err)
}
func (h *Handle) Events(ctx context.Context, after uint64) ([]Frame, error) {
	if h == nil || h.current == nil {
		return nil, failure(lifecycle.Invalid)
	}
	frames, err := h.current.Events(ctx, after)
	if err != nil {
		return nil, failure(err)
	}
	out := make([]Frame, 0, len(frames))
	for _, frame := range frames {
		var event struct {
			Type string `json:"type"`
		}
		if json.Unmarshal(frame.Data, &event) != nil {
			return nil, failure(lifecycle.Unsettled)
		}
		out = append(out, Frame{Sequence: frame.Sequence, Type: event.Type, JSON: append([]byte(nil), frame.Data...)})
	}
	return out, nil
}
func (h *Handle) Acknowledge(ctx context.Context, resultID string) error {
	if h == nil || h.current == nil {
		return failure(lifecycle.Invalid)
	}
	return failure(h.current.Acknowledge(ctx, resultID))
}
func (h *Handle) AcknowledgeFrame(ctx context.Context, sequence uint64) (string, error) {
	if h == nil || h.current == nil {
		return "", failure(lifecycle.Invalid)
	}
	status, err := h.current.AcknowledgeFrame(ctx, sequence)
	return string(status), failure(err)
}
func toInput(i Input) capability.ConversationInput {
	return capability.ConversationInput{Required: toRequired(i.Required), Binding: toBinding(i.Binding), Selection: toSelection(i.Selection), Resolution: toResolution(i.Resolution), Prompt: i.Prompt}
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
func fromSelection(s selection.Selection) Selection {
	return Selection{Provider: s.Provider, Alias: s.Alias, AccountID: s.AccountID, ModelID: s.ModelID, Effort: s.Effort, Mode: s.Mode, ToolsEnabled: s.ToolsEnabled, ConnectorID: s.ConnectorID, ConnectorGrantID: s.ConnectorGrantID}
}

// BusyCode is the Failure code with which StageReadIntent, Confirm, Observe and
// a Handle's reads say that work in flight holds them off. All but Observe answer
// it before they write or change anything. Observe may have written part of the
// event, which the next observation reads again and finishes.
const BusyCode = string(lifecycle.Busy)

// UnavailableCode is the Failure code with which PrepareNext, Send and Observe say
// that no browser was given their command, so it had no effect.
const UnavailableCode = string(lifecycle.Unavailable)

// Confirm queues a staged turn and holds Chat's writer until live answers: true
// publishes the turn, false cancels it before any preparation could reserve it.
// live must not call into Chat. A BusyCode error means nothing changed and
// Confirm may be repeated; every other error is unknown and it is not.
func (h *Handle) Confirm(ctx context.Context, live func() bool) error {
	if h == nil || h.current == nil {
		return failure(lifecycle.Invalid)
	}
	return failure(h.current.Confirm(ctx, live))
}

type ModelResolution struct {
	RequestedAlias, RequestedExecutor, RequestedEffort, RequestedMode string
	Resolved                                                          Selection
	ConfigSHA256, TranslationID                                       string
}
type SelectionEvidence struct {
	Requested         Selection
	Resolution        ModelResolution
	ResolutionSource  string
	Admitted          Selection
	AdmissionSource   string
	Observed          SelectionFacts
	PinnedSource      string
	ObservationSource string
	EvidenceID        string
}

func toResolution(r ModelResolution) selection.ModelResolution {
	return selection.ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: toSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}
}
func fromEvidence(e selection.Evidence) SelectionEvidence {
	r := e.Resolution
	return SelectionEvidence{Requested: fromSelection(e.Requested), Resolution: ModelResolution{RequestedAlias: r.RequestedAlias, RequestedExecutor: r.RequestedExecutor, RequestedEffort: r.RequestedEffort, RequestedMode: r.RequestedMode, Resolved: fromSelection(r.Resolved), ConfigSHA256: r.ConfigSHA256, TranslationID: r.TranslationID}, ResolutionSource: e.ResolutionSource, Admitted: fromSelection(e.Admitted), AdmissionSource: e.AdmissionSource, PinnedSource: e.PinnedSource, Observed: fromFacts(e.Observed), ObservationSource: e.ObservationSource, EvidenceID: e.EvidenceID}
}

type RequiredControls struct{ Model, Effort, Mode, Connector bool }
type ControlFact struct{ Value, Literal, Source string }
type SelectionFacts struct {
	Model, Effort, Mode, Connector ControlFact
	ObservedAtMillis               uint64
}

func toRequired(v RequiredControls) selection.RequiredControls {
	return selection.RequiredControls{Model: v.Model, Effort: v.Effort, Mode: v.Mode, Connector: v.Connector}
}
func fromFact(v selection.ControlFact) ControlFact {
	return ControlFact{Value: v.Value, Literal: v.Literal, Source: string(v.Source)}
}
func fromFacts(v selection.Facts) SelectionFacts {
	return SelectionFacts{Model: fromFact(v.Model), Effort: fromFact(v.Effort), Mode: fromFact(v.Mode), Connector: fromFact(v.Connector), ObservedAtMillis: v.ObservedAtMillis}
}

func historyResult(r capability.ConversationResult) *Result {
	return &Result{Binding: fromBinding(r.Binding), ConversationID: r.ProviderConversationID, UserTurnID: r.ProviderUserTurnID, ReplyID: r.ProviderReplyID, ResultID: r.ResultID, Requested: fromSelection(r.Requested), Observed: fromFacts(r.Observed), Text: r.Text, Evidence: fromEvidence(r.Evidence), Phase: r.Phase, Outcome: r.Outcome, Code: r.Code, Complete: r.Complete, Acknowledged: r.Acknowledged}
}
