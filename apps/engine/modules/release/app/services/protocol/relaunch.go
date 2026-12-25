package protocol

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	"unicode/utf8"
)

// BuildRelaunchArgumentsQuery names the settled phase and this helper.
type BuildRelaunchArgumentsQuery struct {
	Completion string
	Helper     release.HelperSelfIdentity
}

type BuildRelaunchArgumentsResult struct{ Arguments []string }

// BuildRelaunchArguments builds values only. The Release effect owner must
// independently establish a verified target, retain the original owner lease,
// journal launch_requested, dispatch once and preserve an unknown launch. A
// application path is selected only from the admitted installation location.
func (s *Service) BuildRelaunchArguments(ctx context.Context, query BuildRelaunchArgumentsQuery) (*BuildRelaunchArgumentsResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if s.relaunch == nil {
		return nil, internal()
	}
	completion, helper := query.Completion, query.Helper
	if completion != "completed" {
		return nil, failure("launch_phase")
	}
	if helper.PID < 2 || helper.PID > 2147483647 || helper.ProcessStart == "" || !utf8.ValidString(helper.ProcessStart) {
		return nil, failure("launch_helper_identity")
	}
	r := s.request
	if r.RelaunchPresentation != nil && (*r.RelaunchPresentation != "sidecar-only" || !r.Relaunch || r.Predecessor != nil) {
		return nil, failure("launch_presentation")
	}
	hint, err := s.relaunch.Relaunch(client.HelperRelaunchHint{OperationID: r.OperationID, Action: r.Action, Phase: completion, BuildID: r.Target.BuildID, Helper: helper})
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	if err != nil {
		if err == client.ErrHelperSize {
			return nil, failure("launch_hint_bound")
		}
		return nil, internal()
	}
	if len(hint) < 1 || len(hint) > 2048 {
		return nil, failure("launch_hint_bound")
	}
	// The native codec returns captured, single-line ASCII JSON without LF.
	// Trusted composition must not replace that contract with raw argument text.
	selected := r.Home + "/Applications/Farol.app"
	if r.InstallLocation != nil {
		switch *r.InstallLocation {
		case "shared":
			selected = "/Applications/Farol.app"
		case "legacy":
		default:
			return nil, failure("launch_image_unconfirmed")
		}
	}
	arguments := []string{"/usr/bin/open", "-a", selected, "--args", "--farol-installed-update-relaunch=" + string(append([]byte(nil), hint...))}
	if r.RelaunchPresentation != nil {
		arguments = append(arguments, "--preview-window-mode=secondary-visible", "--sidecar-display-only")
	}
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	return &BuildRelaunchArgumentsResult{Arguments: arguments}, nil
}
