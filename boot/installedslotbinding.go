package boot

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	releaseport "github.com/legrch/farol/modules/release/app/port"
	slotapp "github.com/legrch/farol/modules/release/app/services/slotbinding"
	slotnative "github.com/legrch/farol/modules/release/infra/native/slotbinding"
	"github.com/legrch/farol/transport/cli"
	"golang.org/x/sys/unix"
)

// This one-shot mode composes the existing Release publisher. The trusted host
// authenticates this executable and holds update admission, named-route custody
// and the durable unknown fence. No profile, Task, Chat or second journal opens.
func runInstalledSlotBinding(args []string, out io.Writer, diagnostics io.Writer) int {
	return publishInheritedSlotBinding(args, BuildID, 3, 4, time.Now().Add(3*time.Second), out, diagnostics)
}

func publishInheritedSlotBinding(args []string, build string, inputFD, directoryFD int, deadline time.Time, out io.Writer, diagnostics io.Writer) int {
	if len(args) != 2 || args[0] != "--build-id" || args[1] != build || !hexText(build, 64) {
		return 2
	}
	// The child owns its inherited copies. Release borrows only directory until
	// Publish returns; the original parent descriptor stays open independently.
	directory := os.NewFile(uintptr(directoryFD), "farol-installed-operation")
	if directory == nil {
		_ = unix.Close(inputFD)
		return 70
	}
	unix.CloseOnExec(directoryFD)
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	data, readErr := consumeSlotBindingInput(inputFD, deadline)
	code := 70
	if readErr == nil {
		publisher, err := slotnative.New(directory)
		if err == nil {
			response, err := slotapp.New(publisher).Publish(ctx, slotapp.Request{Bytes: data})
			if err != nil || response == nil || response.Result.Decision == releaseport.SlotBindingUnknown {
				code = 75
			} else if response.Result.Decision == releaseport.SlotBindingConfirmed && response.Result.Code == "SLOT_BINDING_OK" {
				code = 0
			}
		}
	}
	if directory.Close() != nil {
		code = 75
	}
	if code == 0 {
		n, err := io.WriteString(out, "SLOT_BINDING_OK\n")
		if err != nil || n != len("SLOT_BINDING_OK\n") {
			return 75 // Visible bytes never permit replay of a lost publication ACK.
		}
	} else {
		fmt.Fprintln(diagnostics, "installed slot binding refused or unconfirmed")
	}
	return code
}

func consumeSlotBindingInput(fd int, deadline time.Time) ([]byte, error) {
	return cli.ReadPipe(fd, "farol-slot-binding-input", deadline, 8192)
}

func hexText(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
