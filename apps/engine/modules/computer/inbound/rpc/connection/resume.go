package connection

import (
	"context"
	"math"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/connection"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var resuming = invocation.Call[wire.ComputerResumeSignal, *computerv1.ResumeSignalled]{
	Request: "ComputerResumeSignal", Response: "ComputerResumeSignalled", Ended: ended[wire.ComputerResumeSignal],
}

// codeInput answers a kind without the members it needs.
const codeInput = "SETTINGS_INPUT_INVALID"

// Resume tells the owner what the desktop knows about the connection that is
// given back. A kind it does not name says that a command was answered.
func (s *Server) Resume(ctx context.Context, in *computerv1.ResumeSignal) (*computerv1.ResumeSignalled, error) {
	// Each kind carries its own members and no other's.
	if (in.GetKind() == "launch") != (in.Launch != nil) || (in.GetKind() == "calledoff") != (in.Drain != nil) {
		return signalled(service.Outcome{Status: service.Refused, Code: codeInput}, ""), nil
	}
	done := signalled(service.Outcome{Status: service.Done}, "")
	var err error
	switch in.GetKind() {
	case "launch":
		launch := in.GetLaunch()
		result, err := s.owner.Launch(ctx, service.LaunchCommand{Environment: launch.GetEnvironment(),
			BuildEnvironment: launch.GetBuildEnvironment(), PreviousRunClean: launch.GetPreviousRunClean(),
			MayStart: launch.GetMayStart(), Successor: launch.GetSuccessor(), Restarts: restarted(launch.GetRestarts())})
		if err != nil {
			return nil, err
		}
		out := signalled(result.Outcome, result.Run)
		out.Folders = looked(result.Folders)
		return out, nil
	case "calledoff":
		result, err := s.owner.CalledOff(ctx, service.CalledOffCommand{Drain: in.GetDrain()})
		if err != nil {
			return nil, err
		}
		return signalled(result.Outcome, result.Run), nil
	case "supersede":
		_, err = s.owner.Supersede(ctx, service.SupersedeCommand{})
	case "close":
		_, err = s.owner.Close(ctx, service.CloseCommand{})
	default:
		_, err = s.owner.Commanded(ctx, service.CommandedCommand{Answered: true})
	}
	if err != nil {
		return nil, err
	}
	return done, nil
}

// restarted reads the starts back. The shape bounds their number.
func restarted(told []*computerv1.ConnectorRestart) (taken connector.Restarts) {
	for number, one := range told[:min(len(told), len(taken))] {
		taken[number] = int64(min(one.GetAtMillis(), math.MaxInt64))
	}
	return taken
}

func signalled(outcome service.Outcome, run string) *computerv1.ResumeSignalled {
	return &computerv1.ResumeSignalled{Status: statuses[outcome.Status], Code: optional(outcome.Code), Outcome: optional(run)}
}

// looked is what the launch found of the folders, nil where it did not look.
func looked(found *capability.LaunchWithdrawal) *computerv1.ResumeFolders {
	if found == nil {
		return nil
	}
	out := &computerv1.ResumeFolders{Vanished: uint32(found.Vanished), Withdrawn: found.Withdrawn, Code: optional(found.Code)}
	for _, drift := range found.Drifts {
		out.Drifts = append(out.Drifts, string(drift))
	}
	return out
}
