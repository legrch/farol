package inspection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/capability"
	"github.com/legrch/farol/modules/chat/app/ports/store"
	"github.com/legrch/farol/modules/chat/app/services/inspection"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/ipc"
	"github.com/legrch/farol/pkg/limit"
	"github.com/legrch/farol/transport/cli"
)

// TerminalName is the exact first argument of the terminal record.
const TerminalName = "record-native-terminal"

// TerminalTimeout bounds the terminal record.
const TerminalTimeout = 2 * time.Second

// receiptDescriptor is the one inherited descriptor --receipt-fd may name.
const receiptDescriptor = 3

// errUnconfirmed is a confirmation that is not the exact reply.
var errUnconfirmed = errors.New("terminal reply not confirmed")

// NewTerminal returns the record-native-terminal command; see RunTerminal.
func NewTerminal(d Dependencies) cli.Command {
	return cli.Command{Name: TerminalName, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return RunTerminal(d, args, in, out, diagnostics)
	}}
}

// RunTerminal records the trusted host's terminal facts after the original
// exact child ended. Flags print their usage to diagnostics on a parse error;
// any invalid flag or observation exits 2, otherwise silently. --receipt-fd=3
// is mandatory and its descriptor is claimed before anything else is opened;
// without it the command exits 2. The deadline starts after parsing. The
// acknowledgement is one JSON line on out, which is then closed; the record
// completes only if the host writes exactly that line back on descriptor 3 and
// ends it within the same deadline. A refused or unknown record exits 1 with
// "farol terminal record: refused or unknown".
// While the record runs, a broken standard output or diagnostics pipe is a
// write error rather than a fatal SIGPIPE, so a vanished host fences the
// store instead of ending the process after the attempt became durable.
func RunTerminal(d Dependencies, args []string, in io.Reader, out io.WriteCloser, diagnostics io.Writer) int {
	flags := flag.NewFlagSet(TerminalName, flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	profile := flags.String("profile", "", "exact backend profile ID")
	root := flags.String("profile-root", "", "selected existing physical private profile root")
	device := flags.String("profile-device", "", "selected root device, canonical decimal")
	inode := flags.String("profile-inode", "", "selected root inode, canonical decimal")
	receipt := flags.String("receipt-fd", "", "inherited confirmation descriptor, must be 3")
	if flags.Parse(args) != nil || flags.NArg() != 0 || *receipt != strconv.Itoa(receiptDescriptor) {
		return 2
	}
	confirmation, err := d.confirmation()
	if err != nil {
		return 2
	}
	// After a read this does nothing; before one nothing depends on it.
	defer confirmation.Close()
	dev, err := strconv.ParseUint(*device, 10, 64)
	if err != nil || dev == 0 || strconv.FormatUint(dev, 10) != *device {
		return 2
	}
	ino, err := strconv.ParseUint(*inode, 10, 64)
	if err != nil || ino == 0 || strconv.FormatUint(ino, 10) != *inode {
		return 2
	}
	raw, err := limit.Read(in, 8192)
	if err != nil || ipc.ValidateJSON(raw) != nil || wire.Validate("CoreTerminalObservation", raw) != nil {
		return 2
	}
	var observation wire.CoreTerminalObservation
	if json.Unmarshal(raw, &observation) != nil || d.Record == nil {
		return 2
	}
	ctx, cancel := d.deadline(TerminalTimeout)
	defer cancel()
	defer brokenPipeIsAnError()()
	if _, err := d.Record(ctx, inspection.RecordCommand{
		Profile: recovery.RecoveryProfile{ProfileID: *profile, Root: *root, Device: dev, Inode: ino},
		Observation: capability.TerminalObservation{HandoffID: observation.HandoffId, ReceiptDigest: observation.ReceiptDigest, AckDigest: observation.AckDigest,
			BackendGeneration: observation.BackendGeneration, HostLifetimeID: observation.HostLifetimeId, ChildLaunchID: observation.ChildLaunchId,
			ExitCode: observation.ExitCode, Signal: observation.Signal, Forced: observation.Forced},
		Acknowledge: func(a store.RecoveryAcknowledgement) error {
			return confirmed(ctx, out, confirmation, wire.CoreRetirementAcknowledged{HandoffId: a.HandoffID, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest})
		},
	}); err != nil {
		fmt.Fprintln(diagnostics, "farol terminal record: refused or unknown")
		return 1
	}
	return 0
}

// confirmed writes reply as one JSON line, closes out so the host sees the
// whole reply, and returns nil only if the host then writes exactly that line
// back and ends the channel by the command's deadline.
func confirmed(ctx context.Context, out io.WriteCloser, confirmation Confirmation, reply any) error {
	encoded, err := json.Marshal(reply)
	if err != nil {
		return err
	}
	if err := cli.RawLine(out, encoded); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	line := append(encoded, '\n')
	deadline, ok := ctx.Deadline()
	if !ok {
		return errUnconfirmed
	}
	echo, err := confirmation.Read(deadline, int64(len(line)))
	if err != nil {
		return err
	}
	if !bytes.Equal(echo, line) {
		return errUnconfirmed
	}
	return nil
}

// brokenPipeIsAnError notifies SIGPIPE until the returned function runs. Go
// ends a process that writes to a broken pipe on descriptor 1 or 2 with
// SIGPIPE unless the program notifies it; notified, the write returns EPIPE.
// Only this command's record is covered: the returned function stops the
// notification and drains it, restoring the default for every other command.
func brokenPipeIsAnError() func() {
	pipe := make(chan os.Signal, 1)
	signal.Notify(pipe, syscall.SIGPIPE)
	return func() {
		signal.Stop(pipe)
		for {
			select {
			case <-pipe:
			default:
				return
			}
		}
	}
}
