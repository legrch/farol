package authority

import (
	"context"
	"encoding/json"
	"strconv"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/invocation"
)

var changing = invocation.Call[wire.ComputerAuthorityChange, *computerv1.AuthorityChanged]{
	Replay: func(in *wire.ComputerAuthorityChange) bool {
		var input struct {
			Commands string `json:"commands"`
		}
		return in.Change != nil && in.Change.Kind == "commands" && json.Unmarshal([]byte(in.Change.Input), &input) == nil && input.Commands == "none"
	},
	Request: "ComputerAuthorityChange", Response: "ComputerAuthorityChanged", Ended: ended[wire.ComputerAuthorityChange],
}

// ChangeAuthority makes the change of one command of the owner.
func (s *Server) ChangeAuthority(ctx context.Context, in *computerv1.AuthorityChange) (*computerv1.AuthorityChanged, error) {
	result, err := s.authority.Apply(ctx, asked(in))
	if err != nil {
		return nil, err
	}
	state, err := s.shown(ctx)
	if err != nil {
		return nil, err
	}
	out := &computerv1.AuthorityChanged{Status: statuses[result.Status], Code: optional(result.Code),
		Stopped: result.ConnectorStopped, Recorded: result.SettingsStopped, State: state,
		HeldBy: optional(string(result.HeldBy)), Running: optional(string(result.Running)), WorkspaceId: optional(result.WorkspaceID),
		Codex: checked(result)}
	if result.WorkspaceID != "" {
		out.Revision = new(strconv.FormatUint(result.Revision, 10))
	}
	if verified := result.Verified; verified != nil {
		out.WritableByOthers, out.Drift = &verified.WritableByOthers, optional(string(verified.Drift))
	}
	return out, nil
}
