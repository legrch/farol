package container

import (
	"io"

	inspectioncommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/inspection"
)

// BuildID is the build these tests compose under; a test that changes it
// changes what it passes to composition and to Run.
var BuildID = "development"

// Run is the command line of the binary, set by serve_test.go.
var Run func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int

// chatInspection is the inspection role as boot registers it.
func chatInspection() inspectioncommand.Dependencies { return ChatInspection(BuildID) }
