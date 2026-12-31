//go:build !linux

package fence

import (
	"context"
	"os"
)

// Supported reports that this build can fence a command. macOS confines its
// commands with infra/clients/process.
const Supported = false

// Run refuses: this platform has no fence and no unfenced mode.
func Run([]string) int {
	return 2
}

// Survey refuses on a platform without a fence.
func Survey(context.Context) (System, error) {
	return System{}, refuse(Confined)
}

// Tools refuses on a platform without a fence.
func Tools(context.Context) ([]Pin, error) {
	return nil, refuse(Confined)
}

// Process is never made here.
type Process struct{}

// Start refuses before anything ran.
func Start(context.Context, Launch) (*Process, error) {
	return nil, refuse(Confined)
}

// Kill has no process to end.
func (*Process) Kill() error { return os.ErrProcessDone }

// Wait observed nothing.
func (*Process) Wait() (Result, error) {
	return Result{}, ErrUnknown
}
