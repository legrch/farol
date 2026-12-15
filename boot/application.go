package boot

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"github.com/legrch/farol/modules/release/app/services/execution"
	"github.com/legrch/farol/modules/release/app/services/helperinput"
	"github.com/legrch/farol/modules/release/app/services/helperprotocol"
	"github.com/legrch/farol/modules/release/app/services/helperrecovery"
	installapp "github.com/legrch/farol/modules/release/app/services/install"
	"github.com/legrch/farol/modules/release/app/services/processwait"
	updaterapp "github.com/legrch/farol/modules/release/app/services/updater"
	installcommand "github.com/legrch/farol/modules/release/command/install"
	"github.com/legrch/farol/modules/release/command/launcher"
	updatercommand "github.com/legrch/farol/modules/release/command/updater"
	desktoplauncher "github.com/legrch/farol/modules/release/infra/native/desktop"
	inputnative "github.com/legrch/farol/modules/release/infra/native/helperinput"
	protocolnative "github.com/legrch/farol/modules/release/infra/native/helperprotocol"
	installnative "github.com/legrch/farol/modules/release/infra/native/install"
	updaternative "github.com/legrch/farol/modules/release/infra/native/updater"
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

// oneShotCommands registers every one-shot command by its exact first argument.
// An entry with another stream signature is a plain forwarding function that
// passes the same values on; no stream is wrapped.
func oneShotCommands() (cli.Table, error) {
	return cli.NewTable(
		launcher.New(launcher.Dependencies{Executable: os.Executable, Launch: desktoplauncher.Run}),
		updatercommand.NewClosed(updatercommand.Dependencies{Closed: updaterapp.New(updaterapp.Dependencies{Custody: updaternative.Custody{Waits: processwait.Waits{}}, Installation: updaternative.Installation{}, Clock: updaternative.Clock{}, Gates: updaternative.Gates{}, Protocols: helperprotocol.Binder{Parser: helperinput.New(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}, Milestones: execution.Milestones{}, Recovery: helperrecovery.Policies{}, Waits: processwait.Waits{}}).Closed, Now: time.Now}),
		updatercommand.NewLive(updatercommand.Dependencies{Live: updaterapp.New(updaterapp.Dependencies{Custody: updaternative.Custody{Waits: processwait.Waits{}}, Installation: updaternative.Installation{}, Clock: updaternative.Clock{}, Gates: updaternative.Gates{}, Protocols: helperprotocol.Binder{Parser: helperinput.New(inputnative.JSONDecoder{}), Codec: protocolnative.JSONCodec{}}, Milestones: execution.Milestones{}, Recovery: helperrecovery.Policies{}, Waits: processwait.Waits{}}).Live, Now: time.Now}),
		cli.Command{Name: "discover-preserved-profile", Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runPreservedProfileDiscovery(args, in, out, diagnostics)
		}},
		cli.Command{Name: "observe-preserved-profile", Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runPreservedProfileObservation(args, in, out, diagnostics)
		}},
		cli.Command{Name: "prepare-preserved-recovery", Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runPreservedProfilePreparation(args, in, out, diagnostics)
		}},
		cli.Command{Name: "publish-installed-slot-binding", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runInstalledSlotBinding(args, out, diagnostics)
		}},
		cli.Command{Name: "prepare-empty-recovery", Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runEmptyRecoveryPreparation(args, in, out, diagnostics)
		}},
		cli.Command{Name: "inspect-empty-recovery", Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runEmptyRecoveryInspection(args, in, out, diagnostics)
		}},
		cli.Command{Name: "inspect-prepared-empty-recovery", Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runPreparedEmptyInspection(args, in, out, diagnostics)
		}},
		cli.Command{Name: "prepare-installed-empty-recovery", Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runInstalledEmptyRecoveryPreparation(args, in, out, diagnostics)
		}},
		cli.Command{Name: "inspect-native-state", Run: func(args []string, _ io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runNativeStateInspection(args, out, diagnostics, inspectNativeState)
		}},
		cli.Command{Name: "inspect-terminated-profile", Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return runTerminatedProfileInspection(args, in, out, diagnostics, inspectTerminatedProfile)
		}},
		cli.Command{Name: "record-native-terminal", Run: runNativeTerminal},
		installcommand.New(installcommand.Dependencies{Swap: installapp.New(installapp.Dependencies{Host: installnative.Host{}, Files: installnative.Files{}, Profile: installnative.Profile{}, Processes: installnative.Processes{}}).Swap}),
	)
}

// Run parses only currently implemented command modes; diagnostics never use stdout.
// A one-shot command runs through the table; serve and every other first token
// follow as before. A table that cannot be built answers like an unknown
// command and writes nothing to stdout.
func Run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	commands, err := oneShotCommands()
	if err != nil {
		fmt.Fprintln(diagnostics, "usage: farol serve --profile <id>")
		return 2
	}
	if code, ok := commands.Dispatch(args, in, out, diagnostics); ok {
		return code
	}
	if len(args) < 1 || args[0] != "serve" {
		fmt.Fprintln(diagnostics, "usage: farol serve --profile <id>")
		return 2
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	profile := flags.String("profile", "", "exact backend profile ID")
	root := flags.String("profile-root", "", "selected existing physical private profile root")
	device := flags.String("profile-device", "", "selected root device, canonical decimal")
	inode := flags.String("profile-inode", "", "selected root inode, canonical decimal")
	owner := flags.String("owner", "", "trusted current owner identity")
	computer := flags.String("computer", "", "trusted current Computer identity")
	home := flags.String("home", "", "explicit independent selected HOME")
	startupMode := flags.String("startup-mode", "normal", "normal runtime or fresh start")
	storeMode := flags.String("store-mode", "", "known first create or existing open; no fallback")
	settingsMutations := flags.Bool("settings-mutations", false, "qualified version 2 profile mutation storage; no migration")
	hostLifetime := flags.String("host-lifetime", "", "trusted initiating host lifetime")
	previousDrain := flags.Bool("previous-host-drain-confirmed", false, "trusted exact-profile previous host drain witness; never inferred from journal")
	childLaunch := flags.String("child-launch", "", "exact child launch identity")
	shellFD := flags.Int("shell-support-fd", 0, "optional inherited trusted Shell metadata descriptor; only 3 is supported")
	var codexReadHost, codexReadTemp codexReadLaunchFlag
	flags.Var(&codexReadHost, "codex-read-host", "optional trusted selected Codex host slot; requires codex-read-temp")
	flags.Var(&codexReadTemp, "codex-read-temp", "exact canonical trusted temp parent for the optional Codex read selection")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || *profile == "" {
		return 2
	}
	if (*startupMode != "normal" && *startupMode != "fresh") || (*shellFD != 0 && *shellFD != 3) {
		return 2
	}
	codexRead, err := decodeCodexReadLaunch(codexReadHost, codexReadTemp, *root != "")
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	if *startupMode == "fresh" && (*root == "" || (*storeMode != "open" && *storeMode != "create") || *hostLifetime == "" || *childLaunch == "" || *previousDrain) {
		return 2
	}
	var launch *NativeLaunch
	if *root != "" {
		dev, err := strconv.ParseUint(*device, 10, 64)
		if err != nil || strconv.FormatUint(dev, 10) != *device || dev == 0 {
			return 2
		}
		ino, err := strconv.ParseUint(*inode, 10, 64)
		if err != nil || strconv.FormatUint(ino, 10) != *inode || ino == 0 {
			return 2
		}
		launch = &NativeLaunch{Profile: ProfileBinding{ProfileID: *profile, Root: *root, Device: dev, Inode: ino}, OwnerID: *owner, ComputerID: *computer, Home: *home, StoreMode: *storeMode, StartupMode: *startupMode, HostLifetimeID: *hostLifetime, ChildLaunchID: *childLaunch, PreviousHostDrainConfirmed: *previousDrain, SettingsMutations: *settingsMutations, CodexRead: codexRead}
	} else if *device != "" || *inode != "" || *owner != "" || *computer != "" || *home != "" || *storeMode != "" || *hostLifetime != "" || *childLaunch != "" || *previousDrain || *settingsMutations || *shellFD != 0 {
		return 2
	}
	if *shellFD == 3 {
		raw, err := readShellLaunchPipe()
		if err != nil {
			fmt.Fprintln(diagnostics, "SHELL_LAUNCH_METADATA_INVALID")
			return 2
		}
		launch.shell, err = decodeShellLaunch(raw, *launch)
		if err != nil {
			fmt.Fprintln(diagnostics, "SHELL_LAUNCH_METADATA_INVALID")
			return 2
		}
	}
	if err := serve(context.Background(), *profile, launch, in, out); err != nil {
		fmt.Fprintln(diagnostics, "farol backend:", err)
		return 1
	}
	return 0
}
