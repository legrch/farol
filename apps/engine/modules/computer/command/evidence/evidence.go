// Package evidence is the inbound adapter of the one-shot support report, which
// the desktop runs where no core is there to write one. It reads the request
// of the desktop's own command from stdin, has the report built and written
// once and answers one line: the receipt with exit 0, or a code with exit 1.
package evidence

import (
	"context"
	"errors"
	"io"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/command"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/pkg/pipe"
)

// Name is the exact first argument of the command.
const Name = "export-support"

const (
	// codeFailed answers a request from which nothing was written.
	codeFailed = "SUPPORT_EXPORT_FAILED"
	// codeUnknown answers one whose file may be there.
	codeUnknown = "SUPPORT_EXPORT_OUTCOME_UNKNOWN"
)

// Dependencies are the decoding of the request and the writing of the report.
type Dependencies struct {
	// Read is the publication one request body asks for, as the desktop's own
	// pipe reads it.
	Read    func([]byte) (service.PublishCommand, bool)
	Publish func(context.Context, service.PublishCommand) (*service.PublishResult, error)
}

// refusal is the line of a command without a receipt.
type refusal struct {
	Code string `json:"code"`
}

// New returns the export-support command. It takes no argument and, with one,
// exits 2 before it touches a stream.
func New(d Dependencies) command.Command {
	return command.Command{Name: Name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, _ io.Writer) int {
		if len(args) != 0 {
			return 2
		}
		receipt, code := publish(d, in)
		if code != "" {
			_ = pipe.Line(out, refusal{Code: code})
			return 1
		}
		// The file is there: a receipt that cannot be delivered is no refusal.
		if pipe.Line(out, receipt) != nil {
			return 3
		}
		return 0
	}}
}

func publish(d Dependencies, in io.Reader) (wire.SupportExportResponse, string) {
	raw, err := limit.Read(in, ipc.MaxFrameBytes)
	if err != nil {
		return wire.SupportExportResponse{}, codeFailed
	}
	command, ok := d.Read(raw)
	if !ok {
		return wire.SupportExportResponse{}, codeFailed
	}
	result, err := d.Publish(context.Background(), command)
	if err != nil {
		var coded *failure.Error
		if failure.Of(err) == failure.Refused && errors.As(err, &coded) {
			return wire.SupportExportResponse{}, coded.Code()
		}
		return wire.SupportExportResponse{}, codeUnknown
	}
	return wire.SupportExportResponse{FileName: result.FileName, Bytes: result.Bytes, Sha256: result.SHA256}, ""
}
