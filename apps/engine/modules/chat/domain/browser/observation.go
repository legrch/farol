package browser

import (
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
)

// Limits apply to semantic UTF-8 text bytes, not JSON's escaped wire size.
// Core separately enforces encoded frame bounds before decoding any response.
const MaxObserveEvents = 128

const MaxObserveTextBytes = 64 * 1024

const MaxObservePageBytes = 256 * 1024

type ObserveRequest struct {
	Binding       turn.Binding
	AfterSequence uint64
	// Limit zero selects MaxObserveEvents; a page can never exceed that cap.
	Limit          int
	DeadlineMillis uint64
}

type ObservationKind string

const (
	Accepted       ObservationKind = "accepted"
	AnswerDelta    ObservationKind = "answer-delta"
	Commentary     ObservationKind = "commentary"
	Status         ObservationKind = "status"
	AwaitingOwner  ObservationKind = "awaiting-owner"
	Completed      ObservationKind = "completed"
	Refused        ObservationKind = "refused"
	OutcomeUnknown ObservationKind = "unknown"
	Quiescent      ObservationKind = "quiescent"
)

type Observation struct {
	ProviderConversationID         string
	UserTurnID, ReplyID, SegmentID string
	Binding                        turn.Binding
	Sequence                       uint64
	ObservedAtMillis               uint64
	Kind                           ObservationKind
	Text                           string
	// Code is optional; a nonempty value is an ASCII classified identifier.
	Code string
}

type ObserveResponse struct {
	Events []Observation
	Gap    bool
}

// ValidateObserveResponse runs after bounded wire decoding, before any event is
// applied. It is observation-only and cannot dispatch/resume Send on failure.
// Pages start after the exact requested sequence and carry the exact binding.
// This is port conformance, not a replacement for domain lifecycle validation.
func ValidateObserveResponse(request ObserveRequest, response *ObserveResponse) error {
	limit := request.Limit
	if limit == 0 {
		limit = MaxObserveEvents
	}
	if limit < 1 || limit > MaxObserveEvents || response == nil || len(response.Events) > limit {
		return domain.ErrObserveInvalid
	}
	if response.Gap {
		return domain.ErrObserveGap
	}
	sequence := request.AfterSequence
	bytes := 0
	for _, event := range response.Events {
		if event.Binding != request.Binding {
			return domain.ErrObserveCorrelation
		}
		if sequence == ^uint64(0) || event.Sequence != sequence+1 {
			return domain.ErrObserveSequence
		}
		switch event.Kind {
		case Accepted, AnswerDelta, Commentary, Status, AwaitingOwner, Completed, Refused, OutcomeUnknown, Quiescent:
		default:
			return domain.ErrObserveInvalid
		}
		if !optionalObservationID(event.ProviderConversationID) || (event.Kind != Accepted && event.ProviderConversationID != "") {
			return domain.ErrObserveInvalid
		}
		if event.Kind == Accepted {
			if request.Binding.Document.ProviderState == turn.ProviderHome && (!opaque.Valid(event.ProviderConversationID) || !opaque.Valid(event.UserTurnID)) {
				return domain.ErrObserveCorrelation
			}
			if request.Binding.Document.ProviderState == turn.ProviderBound && event.ProviderConversationID != "" && event.ProviderConversationID != request.Binding.Document.ConversationID {
				return domain.ErrObserveCorrelation
			}
		}
		if !utf8.ValidString(event.Text) || len(event.Text) > MaxObserveTextBytes || !classifiedObserveCode(event.Code) || !optionalObservationID(event.UserTurnID) || !optionalObservationID(event.ReplyID) || !optionalObservationID(event.SegmentID) {
			return domain.ErrObserveInvalid
		}
		// The page bound includes selected text and classified-code bytes.
		bytes += len(event.ProviderConversationID) + len(event.Text) + len(event.Code) + len(event.UserTurnID) + len(event.ReplyID) + len(event.SegmentID)
		if bytes > MaxObservePageBytes {
			return domain.ErrObserveInvalid
		}
		sequence = event.Sequence
	}
	return nil
}

// Empty is valid for content-only observations. Nonempty codes use the same
// classified ASCII form as result metadata, excluding raw errors and bad UTF-8.
func classifiedObserveCode(value string) bool {
	if len(value) > 120 {
		return false
	}
	for n, ch := range value {
		if ch >= 'A' && ch <= 'Z' {
			continue
		}
		if n > 0 && ((ch >= '0' && ch <= '9') || ch == '_') {
			continue
		}
		return false
	}
	return true
}

func optionalObservationID(value string) bool {
	return value == "" || opaque.Valid(value)
}
