package inspection

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/command"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
)

// StateName is the exact first argument of the native state inspection.
const StateName = "inspect-native-state"

// StateTimeout bounds the native state inspection.
const StateTimeout = 2 * time.Second

// NewState returns the inspect-native-state command; see RunState. Standard
// input is never read.
func NewState(d Dependencies) command.Command {
	return command.Command{Name: StateName, Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunState(d, args, out, diagnostics)
	}}
}

// state is the inspection's one output line: metadata of two components
// observed separately, never a recovery authorization.
type state struct {
	Schema             string `json:"schema"`
	BuildID            string `json:"inspectionBuildId"`
	ProfileID          string `json:"profileId"`
	ProfileRoot        root   `json:"profileRoot"`
	ChatRoot           root   `json:"chatRoot"`
	BackendGeneration  string `json:"observedChatGeneration"`
	ChatSnapshotSHA256 string `json:"chatSnapshotSha256"`
	ChatVersion        int    `json:"chatVersion"`
	ChatWriteCount     int    `json:"chatWriteCount"`
	ChatTurnCount      int    `json:"chatTurnCount"`
	ChatPlanCount      int    `json:"chatPlanCount,omitempty"`
	ChatIncarnations   int    `json:"chatIncarnationCount"`
	ChatRetirement     bool   `json:"chatRetirementRecorded"`
	ComputerRoot       root   `json:"computerRoot"`
	MutationRoot       root   `json:"emptyMutationRoot"`
	MutationLock       root   `json:"mutationLock"`
	RecoveryAuthorized bool   `json:"recoveryAuthorized"`
}

func projectState(buildID string, binding recovery.RecoveryProfile, v *inspection.StateResult) state {
	c, m := v.Lifecycle, v.Mutations
	return state{
		Schema: "farol-native-state-inspection/1", BuildID: buildID, ProfileID: binding.ProfileID,
		ProfileRoot: physical(binding.Device, binding.Inode), ChatRoot: physical(v.Chat.Device, v.Chat.Inode),
		BackendGeneration: c.Scope.BackendGeneration, ChatSnapshotSHA256: hex.EncodeToString(c.SnapshotDigest[:]), ChatVersion: c.Version,
		ChatWriteCount: c.WriteCount, ChatTurnCount: c.TurnCount, ChatIncarnations: len(c.Incarnations), ChatRetirement: c.Retirement != nil,
		ChatPlanCount: c.PlanCount,
		ComputerRoot:  physical(v.Computer.Device, v.Computer.Inode), MutationRoot: physical(m.MutationsDevice, m.MutationsInode), MutationLock: physical(m.LockDevice, m.LockInode),
		RecoveryAuthorized: false,
	}
}

// RunState is the read-only native state diagnostic. Invalid flags exit 2
// with NATIVE_STATE_INSPECTION_INPUT_INVALID; the deadline starts after
// parsing. A refused, missing or late observation exits 1 with
// NATIVE_STATE_INSPECTION_UNAVAILABLE. A line that does not encode exits 1
// silently; a failed or short write, or one that returns at or after the
// deadline, exits 1 with NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED.
func RunState(d Dependencies, args []string, out, diagnostics io.Writer) int {
	binding, ok := profile.ParseBinding(args, d.BuildID)
	if !ok || d.State == nil {
		fmt.Fprintln(diagnostics, "NATIVE_STATE_INSPECTION_INPUT_INVALID")
		return 2
	}
	profile := recovery.RecoveryProfile(binding)
	ctx, cancel := d.deadline(StateTimeout)
	defer cancel()
	value, err := d.State(ctx, inspection.StateQuery{Profile: profile})
	if err != nil || value == nil || ctx.Err() != nil || late(ctx, d.Now) {
		fmt.Fprintln(diagnostics, "NATIVE_STATE_INSPECTION_UNAVAILABLE")
		return 1
	}
	observed := projectState(d.BuildID, profile, value)
	encoded, err := json.Marshal(observed)
	if err != nil {
		return 1
	}
	if pipe.RawLine(out, encoded) != nil || late(ctx, d.Now) {
		fmt.Fprintln(diagnostics, "NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED")
		return 1
	}
	return 0
}
