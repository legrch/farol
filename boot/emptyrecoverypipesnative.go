package boot

import (
	"io"

	"github.com/legrch/farol/transport/cli"
)

func emptyRecoveryDeadlineStreams(in io.Reader, out io.Writer) (io.Reader, io.Writer, func() error, error) {
	return cli.DeadlineStreams(in, out)
}
