package signature

import (
	"bytes"
	"context"
	"os/exec"
	"time"
)

const maximumOutput = 1 << 20

// New is the macOS signature tool.
func New() Codesign {
	return Codesign{run: codesign}
}

// bounded keeps at most maximumOutput bytes and remembers that more came.
type bounded struct {
	bytes.Buffer
	over bool
}

func (b *bounded) Write(p []byte) (int, error) {
	if b.Len()+len(p) > maximumOutput {
		b.over = true
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

func codesign(ctx context.Context, arguments []string) (string, bool) {
	command := exec.CommandContext(ctx, "/usr/bin/codesign", arguments...)
	command.Dir, command.Env = "/", []string{"LANG=C.UTF-8", "PATH=/usr/bin:/bin"}
	var output bounded
	command.Stdout, command.Stderr = &output, &output
	command.WaitDelay = time.Second
	err := command.Run()
	return output.String(), err == nil && ctx.Err() == nil && !output.over
}
