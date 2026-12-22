package container

import (
	"context"
	"io"

	"github.com/legrch/farol/modules/chat/app/ports/store"
	chatinspection "github.com/legrch/farol/modules/chat/app/services/inspection"
	inspectioncommand "github.com/legrch/farol/modules/chat/command/inspection"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

// BuildID is the build these tests compose under; a test that changes it
// changes what it passes to composition and to Run.
var BuildID = "development"

// Run is the command line of the binary, set by serve_test.go.
var Run func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int

// The family's operations under their former boot names, for the native and
// seam tests that drive them directly over the composed service.
type (
	terminatedProfileInspectionInput = store.TerminatedProfileInput
	terminatedProfileInspection      = store.TerminatedProfileInspection
)

// chatInspection is the inspection role as boot registers it.
func chatInspection() inspectioncommand.Dependencies { return ChatInspection(BuildID) }

// inspectNativeState runs the composed native state inspection.
func inspectNativeState(ctx context.Context, binding profile.Binding) (*chatinspection.StateResult, error) {
	return chatInspection().State(ctx, chatinspection.StateQuery{Profile: recovery.RecoveryProfile(binding)})
}

// inspectTerminatedProfile runs the composed terminated-profile inspection.
func inspectTerminatedProfile(ctx context.Context, in terminatedProfileInspectionInput, visit func(terminatedProfileInspection) error) error {
	_, err := chatInspection().Terminated(ctx, chatinspection.TerminatedQuery{Input: in, Visit: visit})
	return err
}

type inspectionRoot struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
}

// nativeStateInspection decodes the inspect-native-state line.
type nativeStateInspection struct {
	Schema             string         `json:"schema"`
	BuildID            string         `json:"inspectionBuildId"`
	ProfileID          string         `json:"profileId"`
	ProfileRoot        inspectionRoot `json:"profileRoot"`
	ChatRoot           inspectionRoot `json:"chatRoot"`
	BackendGeneration  string         `json:"observedChatGeneration"`
	ChatSnapshotSHA256 string         `json:"chatSnapshotSha256"`
	ChatVersion        int            `json:"chatVersion"`
	ChatWriteCount     int            `json:"chatWriteCount"`
	ChatTurnCount      int            `json:"chatTurnCount"`
	ChatPlanCount      int            `json:"chatPlanCount,omitempty"`
	ChatIncarnations   int            `json:"chatIncarnationCount"`
	ChatRetirement     bool           `json:"chatRetirementRecorded"`
	ComputerRoot       inspectionRoot `json:"computerRoot"`
	MutationRoot       inspectionRoot `json:"emptyMutationRoot"`
	MutationLock       inspectionRoot `json:"mutationLock"`
	RecoveryAuthorized bool           `json:"recoveryAuthorized"`
}
