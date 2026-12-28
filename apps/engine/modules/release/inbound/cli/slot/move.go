package slot

import (
	"bytes"
	"context"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/netgex/command"
)

// Placement borrows the supervisor's pinned operation directory until return.
type Placement struct {
	BuildID string
	Place   func(context.Context, *os.File, string, string, []byte) error
}

// NewPlacement consumes one extraction name and the exact slot binding on fd3.
// An unconfirmed effect is never retried, including after a lost final reply.
func NewPlacement(d Placement) command.Command {
	return command.Command{Name: "place-verified-update", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		if len(args) != 4 || args[0] != "--build-id" || args[1] != d.BuildID || !digest.Valid(d.BuildID) || args[2] != "--ready-sha256" || !digest.Valid(args[3]) || d.Place == nil {
			_, _ = io.WriteString(diagnostics, "UPDATE_PLACEMENT_INPUT_INVALID\n")
			return 2
		}
		return perform(out, "UPDATE_PLACED\n", func(ctx context.Context, directory *os.File, name string, payload []byte) error {
			return d.Place(ctx, directory, name, args[3], payload)
		})
	}}
}

type Cleanup struct {
	BuildID string
	Clean   func(context.Context, *os.File, string, string) error
}

// NewCleanup accepts only a pinned directory and its original owner's lease.
func NewCleanup(d Cleanup) command.Command {
	return command.Command{Name: "discard-verified-extraction", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		if len(args) != 2 || args[0] != "--build-id" || args[1] != d.BuildID || !digest.Valid(d.BuildID) || d.Clean == nil {
			_, _ = io.WriteString(diagnostics, "UPDATE_EXTRACTION_INPUT_INVALID\n")
			return 2
		}
		return perform(out, "EXTRACTION_CLEARED\n", func(ctx context.Context, directory *os.File, name string, payload []byte) error {
			return d.Clean(ctx, directory, name, string(payload))
		})
	}}
}

// Retirement consumes a pinned parent, a local download name and its digest.
type Retirement struct {
	BuildID string
	Retire  func(context.Context, *os.File, string, string) error
}

// NewRetirement removes only the local download identified by the inherited input.
func NewRetirement(d Retirement) command.Command {
	return command.Command{Name: "retire-local-download", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		if len(args) != 2 || args[0] != "--build-id" || args[1] != d.BuildID || !digest.Valid(d.BuildID) || d.Retire == nil {
			_, _ = io.WriteString(diagnostics, "LOCAL_DOWNLOAD_INPUT_INVALID\n")
			return 2
		}
		return perform(out, "DOWNLOAD_RETIRED\n", func(ctx context.Context, directory *os.File, name string, payload []byte) error {
			digest, ok := localDownload(name, payload)
			if !ok {
				return io.ErrUnexpectedEOF
			}
			return d.Retire(ctx, directory, name, digest)
		})
	}}
}

// Settlement consumes the pending download and the digest of the ready record.
type Settlement struct {
	BuildID string
	Settle  func(context.Context, *os.File, string, string, string) error
}

// NewSettlement confirms a download only after checking its published ready record.
func NewSettlement(d Settlement) command.Command {
	return command.Command{Name: "settle-local-download", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		if len(args) != 4 || args[0] != "--build-id" || args[1] != d.BuildID || !digest.Valid(d.BuildID) || args[2] != "--ready-sha256" || !digest.Valid(args[3]) || d.Settle == nil {
			_, _ = io.WriteString(diagnostics, "LOCAL_DOWNLOAD_SETTLEMENT_INPUT_INVALID\n")
			return 2
		}
		return perform(out, "DOWNLOAD_SETTLED\n", func(ctx context.Context, directory *os.File, name string, payload []byte) error {
			digest, ok := localDownload(name, payload)
			if !ok {
				return io.ErrUnexpectedEOF
			}
			return d.Settle(ctx, directory, name, digest, args[3])
		})
	}}
}

// LocalPublication holds the owner of the record publication effect.
type LocalPublication struct {
	BuildID string
	Publish func(context.Context, *os.File, string, string, string, string) error
}

// NewLocalPublication accepts a pinned parent and the expected record identities.
func NewLocalPublication(d LocalPublication) command.Command {
	return command.Command{Name: "publish-local-record", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		if len(args) != 2 || args[0] != "--build-id" || args[1] != d.BuildID || !digest.Valid(d.BuildID) || d.Publish == nil {
			_, _ = io.WriteString(diagnostics, "LOCAL_RECORD_INPUT_INVALID\n")
			return 2
		}
		return perform(out, "LOCAL_RECORD_PUBLISHED\n", func(ctx context.Context, parent *os.File, name string, payload []byte) error {
			parts := strings.Split(string(payload), "\n")
			ready, pendingRecord := strings.HasPrefix(name, "ready.json."), strings.HasPrefix(name, "download-pending.json.")
			prefix := "ready.json."
			if pendingRecord {
				prefix = "download-pending.json."
			}
			if (!ready && !pendingRecord) || len(name) != len(prefix)+24 || !lowerHex(name[len(prefix):]) || len(parts) != 3 || !digest.Valid(parts[0]) ||
				(parts[1] != "-" && !digest.Valid(parts[1])) || (parts[2] != "-" && !digest.Valid(parts[2])) ||
				(pendingRecord && (parts[1] != "-" || parts[2] != "-")) || (ready && !digest.Valid(parts[1])) {
				return io.ErrUnexpectedEOF
			}
			return d.Publish(ctx, parent, name, parts[0], parts[1], parts[2])
		})
	}}
}

// InterruptedRetirement owns retirement of a previously interrupted download.
type InterruptedRetirement struct {
	BuildID string
	Retire  func(context.Context, *os.File, string, string) error
}

// NewInterruptedRetirement accepts exactly the pending and receipt digests on fd3.
func NewInterruptedRetirement(d InterruptedRetirement) command.Command {
	return command.Command{Name: "retire-interrupted-download", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		if len(args) != 2 || args[0] != "--build-id" || args[1] != d.BuildID || !digest.Valid(d.BuildID) || d.Retire == nil {
			_, _ = io.WriteString(diagnostics, "INTERRUPTED_DOWNLOAD_INPUT_INVALID\n")
			return 2
		}
		return perform(out, "INTERRUPTED_DOWNLOAD_RETIRED\n", func(ctx context.Context, parent *os.File, pending string, payload []byte) error {
			if !digest.Valid(pending) || !digest.Valid(string(payload)) {
				return io.ErrUnexpectedEOF
			}
			return d.Retire(ctx, parent, pending, string(payload))
		})
	}}
}

func localDownload(name string, payload []byte) (string, bool) {
	if !strings.HasPrefix(name, "download-") || len(name) != len("download-")+32 || !lowerHex(name[len("download-"):]) || !digest.Valid(string(payload)) {
		return "", false
	}
	return string(payload), true
}

func lowerHex(value string) bool {
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func perform(out io.Writer, reply string, effect func(context.Context, *os.File, string, []byte) error) int {
	directory := os.NewFile(directoryDescriptor, "operation")
	if directory == nil {
		return 75
	}
	syscall.CloseOnExec(directoryDescriptor)
	deadline := time.Now().Add(10 * time.Minute)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	data, err := pipe.ReadPipe(inputDescriptor, "verified-update", time.Now().Add(budget), maximum)
	name, binding, ok := bytes.Cut(data, []byte{'\n'})
	confirmed := err == nil && ok && effect(ctx, directory, string(name), binding) == nil
	if directory.Close() != nil || !confirmed || ctx.Err() != nil {
		return 75
	}

	if n, err := io.WriteString(out, reply); err != nil || n != len(reply) {
		return 75
	}
	return 0
}
