package route

import (
	"context"

	"github.com/legrch/farol/modules/chat/domain/turn"
)

type GrantCommand struct {
	Turn  turn.ID
	Epoch uint64
}

type GrantResult struct {
	// Permit: only turn.Granted permits the Send, which Report names by Grant.
	Permit turn.Permit
	Grant  turn.GrantID
}

// Grant answers a page that is about to press Send. Every Send asks. A page that
// never reports a grant leaves a Send possible. A denial ends the attempt: after
// a Stop denied one grant, the turn gets no other, whatever the Stop came to.
func (s *Service) Grant(_ context.Context, cmd GrantCommand) (*GrantResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	kept := s.turns[cmd.Turn]
	switch {
	// The registry has not proven the launch, so the page was not told to run.
	case kept != nil && kept.stage < started:
		return &GrantResult{Permit: turn.DeniedEnded}, nil
	case kept != nil && kept.denied:
		return &GrantResult{Permit: turn.DeniedCancelled}, nil
	}
	next, permit, grant := s.route.Grant(cmd.Turn, cmd.Epoch)
	s.route = next
	if kept != nil && permit == turn.DeniedCancelled {
		kept.denied = true
	}
	return &GrantResult{Permit: permit, Grant: grant}, nil
}

type ReportCommand struct {
	Turn    turn.ID
	Epoch   uint64
	Grant   turn.GrantID
	Outcome turn.Activation
}

// ReportResult says whether the report answered the outstanding grant. One that
// did not changed nothing.
type ReportResult struct{ Accepted bool }

// Report takes what came back of a granted Send.
func (s *Service) Report(_ context.Context, cmd ReportCommand) (*ReportResult, error) {
	s.parts.Gate.Lock()
	defer s.parts.Gate.Unlock()
	next, accepted := s.route.Report(cmd.Turn, cmd.Epoch, cmd.Grant, cmd.Outcome)
	s.route = next
	return &ReportResult{accepted}, nil
}
