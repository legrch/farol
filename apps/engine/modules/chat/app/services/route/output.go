package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// The tool calls of a turn and the outputs the host sends back.

type CallCommand struct {
	Turn turn.ID
	// Request names the page's own request for a tool, so that a repeat of it is
	// not a second call.
	Request string
	// Digest covers the call as the host will have to send it back.
	Digest string
}

type CallResult struct{ CallID string }

// Call issues the next tool call of a turn. Its entropy is drawn once for a
// request of the page.
func (s *Service) Call(_ context.Context, cmd CallCommand) (*CallResult, error) {
	s.parts.Gate.Lock()
	kept := s.turns[cmd.Turn]
	if kept == nil || cmd.Request == "" {
		s.parts.Gate.Unlock()
		return nil, turn.CallState
	}
	entropy := kept.calls[cmd.Request]
	s.parts.Gate.Unlock()

	if entropy == "" {
		drawn, err := s.parts.Entropy.Draw()
		if err != nil {
			return nil, turn.CallState
		}
		entropy = drawn
	}

	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	// Another delivery of the same request may have been issued meanwhile.
	if issued := kept.calls[cmd.Request]; issued != "" {
		entropy = issued
	}
	next, issue := s.route.Call(cmd.Turn, entropy, cmd.Digest)
	s.route = next
	if issue.Code != "" {
		return nil, issue.Code
	}
	if kept.calls == nil {
		kept.calls = map[string]string{}
	}
	kept.calls[cmd.Request] = entropy
	return &CallResult{issue.CallID}, nil
}

type PendingQuery struct{ Turn turn.ID }

type PendingResult struct {
	CallID  string
	Pending bool
}

// Pending is the call a response may still announce. A writer asks before every
// part of a function call.
func (s *Service) Pending(_ context.Context, query PendingQuery) (*PendingResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	id, pending := s.route.Pending(query.Turn)
	return &PendingResult{id, pending}, nil
}

type OutputCommand struct {
	Turn   turn.ID
	Replay turn.Replay
}

type OutputResult struct {
	CallID string
	// Round names the response of the accepted continuation.
	Round turn.RoundID
	// Host and Code are set when the page had already ended: the response says
	// so at once.
	Host turn.Host
	Code turn.Code
	// Reason says why a continuation was refused.
	Reason turn.Code
}

// Output accepts the output of the pending call and opens the next response. A
// refusal leaves the call pending; its result carries the reason. A continuation
// that arrives while a response is open is refused.
func (s *Service) Output(_ context.Context, cmd OutputCommand) (*OutputResult, error) {
	s.parts.Gate.Lock()
	kept := s.turns[cmd.Turn]
	next, reply := s.route.Output(cmd.Turn, cmd.Replay)
	switch {
	case reply.Code != "":
		s.parts.Gate.Unlock()
		return &OutputResult{Reason: reply.Reason}, reply.Code
	// The Route does not know when a response closes. Its answer is dropped, so
	// the call stays pending.
	case kept.round != 0:
		s.parts.Gate.Unlock()
		return &OutputResult{Reason: turn.ContinuationInvalid}, turn.ContinuationInvalid
	}
	s.route = next
	kept.round = reply.Round
	var alarm client.Alarm
	if reply.Settlement.Host != turn.HostNothing {
		alarm = s.drop(cmd.Turn)
	}
	s.parts.Gate.Unlock()
	s.stop(alarm)
	return &OutputResult{CallID: reply.CallID, Round: reply.Round, Host: reply.Settlement.Host, Code: reply.Settlement.Code}, nil
}

type FinishCommand struct {
	Turn  turn.ID
	Round turn.RoundID
}

type FinishResult struct{}

// Finish records that the response named was written to its end.
func (s *Service) Finish(_ context.Context, cmd FinishCommand) (*FinishResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	if kept := s.turns[cmd.Turn]; kept != nil && kept.round == cmd.Round {
		kept.round = 0
	}
	return &FinishResult{}, nil
}
