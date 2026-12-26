package sweep

import (
	"context"
	"os"
	"os/exec"
	"strconv"
)

func used(ctx context.Context, _ string) ([]string, error) {
	open, err := output(listOpen(ctx))
	if err != nil {
		return nil, err
	}
	commands, err := output(listCommands(ctx))
	if err != nil {
		return nil, err
	}
	return listed(open, commands, os.Getpid())
}

func listOpen(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "/usr/sbin/lsof", "-w", "-n", "-P", "-u", strconv.Itoa(os.Getuid()), "-F", "pn")
}

func listCommands(ctx context.Context) *exec.Cmd {
	return exec.CommandContext(ctx, "/bin/ps", "-axww", "-o", "command=")
}
