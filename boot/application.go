package boot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	inspectioncommand "github.com/legrch/farol/modules/chat/command/inspection"
	recoverycommand "github.com/legrch/farol/modules/chat/command/recovery"
	launchcommand "github.com/legrch/farol/modules/computer/command/launch"
	shellinfra "github.com/legrch/farol/modules/computer/infra/shell"
	"github.com/legrch/farol/modules/release/app/services/execution"
	"github.com/legrch/farol/modules/release/app/services/helperinput"
	"github.com/legrch/farol/modules/release/app/services/helperprotocol"
	"github.com/legrch/farol/modules/release/app/services/helperrecovery"
	installapp "github.com/legrch/farol/modules/release/app/services/install"
	"github.com/legrch/farol/modules/release/app/services/processwait"
	updaterapp "github.com/legrch/farol/modules/release/app/services/updater"
	installcommand "github.com/legrch/farol/modules/release/command/install"
	"github.com/legrch/farol/modules/release/command/launcher"
	slotcommand "github.com/legrch/farol/modules/release/command/slot"
	updatercommand "github.com/legrch/farol/modules/release/command/updater"
	desktoplauncher "github.com/legrch/farol/modules/release/infra/native/desktop"
	inputnative "github.com/legrch/farol/modules/release/infra/native/helperinput"
	protocolnative "github.com/legrch/farol/modules/release/infra/native/helperprotocol"
	installnative "github.com/legrch/farol/modules/release/infra/native/install"
	slotnative "github.com/legrch/farol/modules/release/infra/native/slotbinding"
	updaternative "github.com/legrch/farol/modules/release/infra/native/updater"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	"github.com/legrch/farol/transport/cli"
	"github.com/legrch/farol/transport/desktop"
)

// BuildID is set by the build via -ldflags; it cannot be overridden by a client.
var BuildID = "development"

type nativeApplication interface {
	Methods() (map[string]desktop.Method, error)
	Close() error
}

func Serve(ctx context.Context, profileID string, in io.ReadCloser, out io.WriteCloser) error {
	return serve(ctx, profileID, nil, in, out)
}

func serve(ctx context.Context, profileID string, launch *NativeLaunch, in io.ReadCloser, out io.WriteCloser) (result error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return err
	}
	generation := hex.EncodeToString(bytes[:])
	var native nativeApplication
	methods, err := taskMethods()
	if err != nil {
		return err
	}
	if launch != nil {
		native, err = NewNativeRuntime(ctx, *launch, generation)
		if err != nil {
			return err
		}
		defer func() { result = errors.Join(result, native.Close()) }()
		nativeMethods, err := native.Methods()
		if err != nil {
			return err
		}
		methods, err = desktop.Merge(methods, nativeMethods)
		if err != nil {
			return errors.New("native_method_conflict")
		}
	}
	server, err := desktop.New(desktop.Config{BuildID: BuildID, ProfileID: profileID, Generation: generation, Methods: methods})
	if err != nil {
		return err
	}
	return server.Serve(ctx, in, out)
}

// commandTable registers every command, serve included, by its exact first
// argument. An entry with another stream signature is a plain forwarding
// function that passes the same values on; no stream is wrapped.
func commandTable() (cli.Table, error) {
	return cli.NewTable(
		launcher.New(launcher.Dependencies{Executable: os.Executable, Launch: desktoplauncher.Run}),
		updatercommand.NewClosed(updatercommand.Dependencies{Closed: updaterapp.New(updaterapp.Dependencies{Custody: updaternative.Custody{Waits: processwait.Waits{}}, Installation: updaternative.Installation{}, Clock: updaternative.Clock{}, Gates: updaternative.Gates{}, Protocols: helperprotocol.Binder{Parser: helperinput.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}, Milestones: execution.Milestones{}, Recovery: helperrecovery.Policies{}, Waits: processwait.Waits{}}).Closed, Now: time.Now}),
		updatercommand.NewLive(updatercommand.Dependencies{Live: updaterapp.New(updaterapp.Dependencies{Custody: updaternative.Custody{Waits: processwait.Waits{}}, Installation: updaternative.Installation{}, Clock: updaternative.Clock{}, Gates: updaternative.Gates{}, Protocols: helperprotocol.Binder{Parser: helperinput.NewRequests(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}, Milestones: execution.Milestones{}, Recovery: helperrecovery.Policies{}, Waits: processwait.Waits{}}).Live, Now: time.Now}),
		recoverycommand.NewDiscover(chatRecovery()),
		recoverycommand.NewObserve(chatRecovery()),
		recoverycommand.NewPreserve(chatRecovery()),
		slotcommand.New(slotcommand.Dependencies[*slotnative.Publisher]{BuildID: BuildID, Open: slotnative.New}),
		recoverycommand.NewPrepare(chatRecovery()),
		recoverycommand.NewInspect(chatRecovery()),
		recoverycommand.NewInspectPrepared(chatRecovery()),
		recoverycommand.NewPrepareInstalled(chatRecovery()),
		inspectioncommand.NewState(chatInspection()),
		inspectioncommand.NewTerminated(chatInspection()),
		inspectioncommand.NewTerminal(chatInspection()),
		installcommand.New(installcommand.Dependencies{Swap: installapp.New(installapp.Dependencies{Host: installnative.Host{}, Files: installnative.Files{}, Profile: installnative.Profile{}, Processes: installnative.Processes{}}).Swap}),
		launchcommand.New(launchcommand.Dependencies[codexReadLaunchFlag, *codexReadLaunchFlag, *delegation.ReadLaunch, *shellinfra.Config]{DecodeRead: decodeCodexReadLaunch, DecodeShell: decodeShellLaunch, ShellLimit: shellinfra.LaunchMaximumBytes, Serve: serve}),
	)
}

// Run dispatches the exact first argument to its command; diagnostics never use
// stdout. Anything else, and a table that cannot be built, answers with the
// usage line and writes nothing to stdout.
func Run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	commands, err := commandTable()
	if err != nil {
		fmt.Fprintln(diagnostics, "usage: farol serve --profile <id>")
		return 2
	}
	if code, ok := commands.Dispatch(args, in, out, diagnostics); ok {
		return code
	}
	fmt.Fprintln(diagnostics, "usage: farol serve --profile <id>")
	return 2
}
