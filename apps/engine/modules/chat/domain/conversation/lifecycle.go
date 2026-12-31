package conversation

import (
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

const (
	identifierLimit = 120
	labelLimit      = 80
	capabilityLimit = 120
	codeLimit       = 160
	addressLimit    = 2048
)

// Lifecycle is what a live tab is doing. The values are the stored words.
type Lifecycle string

const (
	Idle         Lifecycle = "idle"
	Running      Lifecycle = "running"
	Cancelled    Lifecycle = "cancelled"
	TabCompleted Lifecycle = "completed"
	Failed       Lifecycle = "failed"
	Unknown      Lifecycle = "outcome_unknown"
)

func (l Lifecycle) valid() bool {
	return l == Idle || l == Running || l == Cancelled || l == TabCompleted || l == Failed || l == Unknown
}

// Tab is the durable part of a live tab. An empty model, mode or URL means
// none; a codec must refuse a file that holds an empty string there.
type Tab struct {
	ID, SessionID, TurnID         string
	Label                         string
	RequestedModel, ObservedModel string
	RequestedMode, ObservedMode   string
	HasComputer, Pinned           bool
	Lifecycle                     Lifecycle
	Agent                         AgentSummary
	Context                       ContextSummary
	ConversationURL               string
}

// Presence keeps the difference the file keeps between a summary that was never
// written and one that was cleared to null.
type Presence uint8

const (
	Omitted Presence = iota
	Cleared
	Reported
)

// Portable reports that the task's identities and its conversation address can
// be carried as they are. The file allows half of a surrogate pair, which no
// frame of the desktop protocol does, and a replacement in its place could make
// two identities meet.
func (t Tab) Portable() bool {
	return utf8.ValidString(t.ID) && utf8.ValidString(t.SessionID) && utf8.ValidString(t.TurnID) &&
		utf8.ValidString(t.Agent.WorkspaceID) && utf8.ValidString(t.ConversationURL)
}

// normalized returns the task as the file would hold it, or a refusal.
// Identities are opaque and kept as they are; labels are trimmed.
func (t Tab) normalized() (Tab, error) {
	if !bounded(t.ID, identifierLimit) || !bounded(t.SessionID, identifierLimit) ||
		!bounded(t.TurnID, identifierLimit) || !t.Lifecycle.valid() ||
		!t.Agent.valid() || !t.Context.valid() {
		return Tab{}, domain.ErrConversationValue
	}
	label := trim(t.Label)
	if !bounded(label, labelLimit) {
		return Tab{}, domain.ErrConversationValue
	}
	t.Label = label
	for _, value := range []*string{&t.RequestedModel, &t.ObservedModel, &t.RequestedMode, &t.ObservedMode} {
		if *value == "" {
			continue
		}
		*value = trim(*value)
		if !bounded(*value, capabilityLimit) {
			return Tab{}, domain.ErrConversationValue
		}
	}
	url, ok := tabAddress(t.ConversationURL)
	if !ok {
		return Tab{}, domain.ErrConversationValue
	}
	t.ConversationURL = url
	return t, nil
}
