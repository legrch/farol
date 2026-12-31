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
	UserID, ReplyID             string
	Accepted, Complete          bool
	limit                       int
	previousUser, previousReply string
	segments                    []Segment
	text                        string
}

func New(limit int, previousUser, previousReply string) State {
	return State{limit: limit, previousUser: previousUser, previousReply: previousReply}
}
func (s State) Text() string { return s.text }
func (s State) Accept(user string) (State, bool, error) {
	if !opaque.Valid(user) || user == s.previousUser {
		return s, false, domain.ErrOutputCorrelation
	}
	if s.Accepted {
		if user == s.UserID {
			return s, true, nil
		}
		return s, false, domain.ErrOutputCorrelation
	}
	if s.Complete {
		return s, false, domain.ErrOutputCorrelation
	}
	s.Accepted, s.UserID = true, user
	return s, false, nil
}
func (s State) Block(user, reply, segment, text string) (State, bool, error) {
	if !s.Accepted || user != s.UserID || !opaque.Valid(reply) || reply == s.previousReply || (s.ReplyID != "" && s.ReplyID != reply) {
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
	if s.Complete {
		return s, false, domain.ErrOutputCorrelation
	}
	if len(s.segments) >= MaxSegments || len(s.text)+len(text) > s.limit {
		return s, false, domain.ErrOutputCapacity
	}
	s.segments = append(append([]Segment(nil), s.segments...), Segment{segment, text})
	s.ReplyID, s.text = reply, s.text+text
	return s, false, nil
}
func (s State) Finish(user, reply string) (State, error) {
	if !s.Accepted || len(s.segments) == 0 || s.Complete || user != s.UserID || reply != s.ReplyID {
		return s, domain.ErrOutputCorrelation
	}
	s.Complete = true
	return s, nil
}

// Repeats says a completion of this turn and reply was already applied.
func (s State) Repeats(user, reply string) bool {
	return s.Complete && s.UserID == user && s.ReplyID == reply
}

// Names says an event is of exactly the turn and reply held, as one that
// settles them must be.
func (s State) Names(user, reply string) bool {
	return user == s.UserID && reply == s.ReplyID
}

// Ends accepts an unnamed failure before acceptance, but never a late event
// from the preceding turn. After acceptance the known anchors must match.
func (s State) Ends(user, reply string) bool {
	if user != "" && user == s.previousUser || reply != "" && reply == s.previousReply {
		return false
	}
	return !s.Accepted || user == s.UserID && (s.ReplyID == "" || reply == s.ReplyID)
}
