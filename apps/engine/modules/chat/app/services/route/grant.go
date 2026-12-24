package route

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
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

// Grant answers a page that is about to press Send. Every Send asks. A grant
// cannot be taken back from here: a page that never reports it leaves a Send
// possible, and only client.Page.Stop can leave it unused. A denial ends the
// attempt: after a Stop denied one grant, the turn gets no other, whatever the
// Stop came to.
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

// ReportResult says whether the report was taken. One that was not changed
// nothing.
type ReportResult struct{ Accepted bool }

// Report takes what came back of a granted Send. A page reports before it says
// how its run or a Stop ended. A report that may have sent and either broke a
// proven Stop or came too late is logged.
func (s *Service) Report(_ context.Context, cmd ReportCommand) (*ReportResult, error) {
	s.parts.Gate.Lock()
	next, report := s.route.Report(cmd.Turn, cmd.Epoch, cmd.Grant, cmd.Outcome)
	s.route = next
	s.parts.Gate.Unlock()
	switch {
	case report.Code != "":
		s.parts.Log.Println(report.Code)
	case !report.Accepted && cmd.Outcome.MayHaveSent():
		s.parts.Log.Println("route send report was not taken")
	}
	return &ReportResult{report.Accepted}, nil
}
