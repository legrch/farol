package install

import (
	"context"
	"os/exec"
)

// Processes is the running process inventory.
type Processes struct{}

// List is the "pid comm" inventory of every process.
func (Processes) List(ctx context.Context) ([]byte, error) { return listProcesses(ctx) }

// Resolve is a process's executable path, "" when it has exited.
func (Processes) Resolve(ctx context.Context, pid int) (string, error) {
	return resolveExecutable(ctx, pid)
}

func listProcesses(ctx context.Context) ([]byte, error) {
	return exec.CommandContext(ctx, "/bin/ps", "-ww", "-axo", "pid=,comm=").Output()
}
