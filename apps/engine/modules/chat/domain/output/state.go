// Package output reduces committed semantic browser blocks without DOM knowledge.
// A stable segment identifies content; equal text is not an identity. State is
// copied before publication and retains only bounded explicit delivery content.
package output

import (
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"

	opaque "github.com/legrch/farol/apps/engine/kernel/domain/id"
)

const MaxSegments = 128

type Segment struct{ ID, Text string }
type State struct {
	userID, replyID             string
	accepted, complete          bool
	limit                       int
	previousUser, previousReply string
	segments                    []Segment
	text                        string
}

func New(limit int, previousUser, previousReply string) State {
	return State{limit: limit, previousUser: previousUser, previousReply: previousReply}
}
func (s State) UserID() string  { return s.userID }
func (s State) ReplyID() string { return s.replyID }
func (s State) Accepted() bool  { return s.accepted }
func (s State) Complete() bool  { return s.complete }
func (s State) Text() string    { return s.text }
func (s State) Accept(user string) (State, bool, error) {
	if !opaque.Valid(user) || user == s.previousUser {
		return s, false, domain.ErrOutputCorrelation
	}
	if s.accepted {
		if user == s.userID {
			return s, true, nil
		}
		return s, false, domain.ErrOutputCorrelation
	}
	if s.complete {
		return s, false, domain.ErrOutputCorrelation
	}
	s.accepted, s.userID = true, user
	return s, false, nil
}
func (s State) Block(user, reply, segment, text string) (State, bool, error) {
	if !s.accepted || user != s.userID || !opaque.Valid(reply) || reply == s.previousReply || (s.replyID != "" && s.replyID != reply) {
		return s, false, domain.ErrOutputCorrelation
	}
	if !opaque.Valid(segment) || text == "" || !utf8.ValidString(text) {
		return s, false, domain.ErrOutputInvalid
	}
	for _, old := range s.segments {
		if old.ID == segment {
			if old.Text == text {
				return s, true, nil
			}
			return s, false, domain.ErrOutputChanged
		}
	}
	if s.complete {
		return s, false, domain.ErrOutputCorrelation
	}
	if len(s.segments) >= MaxSegments || len(s.text)+len(text) > s.limit {
		return s, false, domain.ErrOutputCapacity
	}
	s.segments = append(append([]Segment(nil), s.segments...), Segment{segment, text})
	s.replyID, s.text = reply, s.text+text
	return s, false, nil
}
func (s State) Finish(user, reply string) (State, error) {
	if !s.accepted || len(s.segments) == 0 || s.complete || user != s.userID || reply != s.replyID {
		return s, domain.ErrOutputCorrelation
	}
	s.complete = true
	return s, nil
}

// Repeats says a completion of this turn and reply was already applied.
func (s State) Repeats(user, reply string) bool {
	return s.complete && s.userID == user && s.replyID == reply
}

// Names says an event is of exactly the turn and reply held, as one that
// settles them must be.
func (s State) Names(user, reply string) bool {
	return user == s.userID && reply == s.replyID
}

// Ends accepts an unnamed failure before acceptance, but never a late event
// from the preceding turn. After acceptance the known anchors must match.
func (s State) Ends(user, reply string) bool {
	if user != "" && user == s.previousUser || reply != "" && reply == s.previousReply {
		return false
	}
	return !s.accepted || user == s.userID && (s.replyID == "" || reply == s.replyID)
}
