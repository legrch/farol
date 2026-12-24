// Package slot is the inbound adapter of the publish-installed-slot-binding
// command. The trusted host authenticates this executable and holds update
// admission, named-route custody and the durable unknown fence; the command
// publishes one immutable binding through the Release service. No profile,
// Task, Chat or second journal opens.
package slot

import (
	"context"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/store"
	slotapp "github.com/legrch/farol/apps/engine/modules/release/app/services/slot"
	"github.com/legrch/farol/pkg/command"
	"github.com/legrch/farol/pkg/pipe"
	"io"
	"os"
	"syscall"
	"time"
)

// Name is the exact first argument that selects the command.
const Name = "publish-installed-slot-binding"

// The host passes the binding bytes on descriptor 3 and its held operation
// directory on descriptor 4.
const (
	inputDescriptor     = 3
	directoryDescriptor = 4
)

const (
	budget       = 3 * time.Second
	maximum      = 8192
	confirmation = "SLOT_BINDING_OK\n"
)

// Dependencies are what the command needs from its caller.
type Dependencies[P store.SlotBindingPublisher] struct {
	// BuildID is the compiled identity the host must repeat.
	BuildID string
	// Open builds the publisher over the borrowed operation directory.
	Open store.SlotBindingFactory[*os.File, P]
}

// New returns the publish-installed-slot-binding command. Its one deadline
// starts when the command does. A crossed or malformed build identity exits 2
// before any descriptor is touched. Exit 0 follows only a confirmed
// publication and the complete SLOT_BINDING_OK line; an unknown publication, a
// short line or a failed directory close exits 75 and never permits replay;
// every other refusal exits 70. Standard input is not used.
func New[P store.SlotBindingPublisher](dependencies Dependencies[P]) command.Command {
	return command.Command{Name: Name, Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return publish(dependencies, args, inputDescriptor, directoryDescriptor, time.Now().Add(budget), out, diagnostics)
	}}
}

func publish[P store.SlotBindingPublisher](dependencies Dependencies[P], args []string, inputFD, directoryFD int, deadline time.Time, out, diagnostics io.Writer) int {
	build := dependencies.BuildID
	if len(args) != 2 || args[0] != "--build-id" || args[1] != build || !identity(build) {
		return 2
	}
	// The child owns its inherited copies. Release borrows only directory until
	// Publish returns; the original parent descriptor stays open independently.
	directory := os.NewFile(uintptr(directoryFD), "farol-installed-operation")
	if directory == nil {
		_ = syscall.Close(inputFD)
		return 70
	}
	syscall.CloseOnExec(directoryFD)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	data, readErr := pipe.ReadPipe(inputFD, "farol-slot-binding-input", deadline, maximum)
	code := 70
	if readErr == nil {
		publisher, err := dependencies.Open(directory)
		if err == nil {
			published, err := slotapp.New(publisher).Publish(ctx, slotapp.PublishCommand{Bytes: data})
			if err != nil || published == nil || published.Result.Decision == store.SlotBindingUnknown {
				code = 75
			} else if published.Result.Decision == store.SlotBindingConfirmed && published.Result.Code == "SLOT_BINDING_OK" {
				code = 0
			}
		}
	}
	if directory.Close() != nil {
		code = 75
	}
	if code == 0 {
		n, err := io.WriteString(out, confirmation)
		if err != nil || n != len(confirmation) {
			return 75 // Visible bytes never permit replay of a lost publication ACK.
		}
	} else {
		fmt.Fprintln(diagnostics, "installed slot binding refused or unconfirmed")
	}
	return code
}

// identity reports whether value is a build identity of 64 lowercase hex digits.
func identity(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
