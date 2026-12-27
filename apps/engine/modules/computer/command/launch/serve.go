package launch

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"

	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/progress"
	"github.com/legrch/netgex/command"
)

// lifetimeDescriptors are the only ones the launcher's lifetime pipes may come on.
const lifetimeDescriptors = "4,5"

// Name is the exact first argument that selects the command.
const Name = "serve"

// Flag is the value of one Codex read flag: a value of type F that the flag
// package fills through its pointer. The Task module owns how it counts.
type Flag[F any] interface {
	*F
	flag.Value
}

// Dependencies are what the command needs from its caller.
type Dependencies[F any, P Flag[F], R Read, S any] struct {
	// DecodeRead takes the two Codex read flags as one optional pair. native
	// reports whether a profile root was selected. Its error text is the
	// diagnostic line.
	DecodeRead func(host, temp F, native bool) (R, error)
	// DecodeShell turns the inherited payload into the launch's Shell selection.
	DecodeShell func(raw []byte, launch Launch[R, S]) (S, error)
	// ShellLimit bounds the inherited Shell payload in bytes.
	ShellLimit int64
	// Serve serves one profile until it ends; launch is nil without a profile
	// root.
	Serve func(ctx context.Context, profileID string, launch *Launch[R, S], in io.ReadCloser, out io.WriteCloser) error
}

// New returns the serve command. Every refused launch exits 2 before the server
// starts: silently, except for the flag package's own message, an invalid Codex
// read pair and invalid Shell metadata. Descriptor 3 is read only after every
// flag check and only when asked for. A server failure exits 1 with its error;
// a finished server exits 0. Stdout belongs to the server.
func New[F any, P Flag[F], R Read, S any](dependencies Dependencies[F, P, R, S]) command.Command {
	return command.Command{Name: Name, Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
		return serve(telling(dependencies, diagnostics), shellDescriptor, args, in, out, diagnostics)
	}}
}

// telling serves under a context whose long reads are reported on the
// diagnostics, so that the desktop waits for a start that still reads its
// history. A desktop that does not know the line leaves it unread.
func telling[F any, P Flag[F], R Read, S any](dependencies Dependencies[F, P, R, S], diagnostics io.Writer) Dependencies[F, P, R, S] {
	next := dependencies.Serve
	dependencies.Serve = func(ctx context.Context, profileID string, launch *Launch[R, S], in io.ReadCloser, out io.WriteCloser) error {
		return next(progress.To(ctx, diagnostics), profileID, launch, in, out)
	}
	return dependencies
}

// serve takes the descriptor the Shell payload is read from; the flag that asks
// for it names only 3.
func serve[F any, P Flag[F], R Read, S any](dependencies Dependencies[F, P, R, S], descriptor int, args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	flags := flag.NewFlagSet(Name, flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	id := flags.String("profile", "", "exact backend profile ID")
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
	lifetimeFDs := flags.String("desktop-lifetime-fds", "", "optional inherited lifetime pipes of the desktop launcher; only 4,5 is supported")
	var state once
	flags.Var(&state, "state-directory", "optional desktop state directory of the live tasks and the promotion lease")
	var codexReadHost, codexReadTemp F
	flags.Var(P(&codexReadHost), "codex-read-host", "optional trusted selected Codex host slot; requires codex-read-temp")
	flags.Var(P(&codexReadTemp), "codex-read-temp", "exact canonical trusted temp parent for the optional Codex read selection")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || *id == "" {
		return 2
	}
	if (*startupMode != "normal" && *startupMode != "fresh") || (*shellFD != 0 && *shellFD != shellDescriptor) || (*lifetimeFDs != "" && (*lifetimeFDs != lifetimeDescriptors || *root == "")) {
		return 2
	}
	codexRead, err := dependencies.DecodeRead(codexReadHost, codexReadTemp, *root != "")
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	if *startupMode == "fresh" && (*root == "" || (*storeMode != "open" && *storeMode != "create") || *hostLifetime == "" || *childLaunch == "" || *previousDrain) {
		return 2
	}
	// Given at all, it is one absolute, clean path of a native launch.
	if state.count != 0 && (state.count != 1 || *root == "" || !profile.ValidPath(state.value)) {
		return 2
	}
	var launch *Launch[R, S]
	if *root != "" {
		dev, ok := identity(*device)
		if !ok {
			return 2
		}
		ino, ok := identity(*inode)
		if !ok {
			return 2
		}
		launch = &Launch[R, S]{Profile: profile.Binding{ProfileID: *id, Root: *root, Device: dev, Inode: ino}, OwnerID: *owner, ComputerID: *computer, Home: *home, StoreMode: *storeMode, StartupMode: *startupMode, HostLifetimeID: *hostLifetime, ChildLaunchID: *childLaunch, PreviousHostDrainConfirmed: *previousDrain, SettingsMutations: *settingsMutations, CodexRead: codexRead, StateDirectory: state.value}
		if *lifetimeFDs != "" {
			launch.DesktopLifetime = [2]int{4, 5}
		}
	} else if *device != "" || *inode != "" || *owner != "" || *computer != "" || *home != "" || *storeMode != "" || *hostLifetime != "" || *childLaunch != "" || *previousDrain || *settingsMutations || *shellFD != 0 {
		return 2
	}
	if *shellFD == shellDescriptor {
		selection, err := shell(dependencies, descriptor, *launch)
		if err != nil {
			fmt.Fprintln(diagnostics, err)
			return 2
		}
		launch.Shell = selection
	}
	// The desktop may be gone with both ends of its pipe. A reply or the
	// diagnostic line then fails as a write and does not end the process before
	// serve has saved and closed what it owns.
	defer pipe.BrokenPipeIsAnError()()
	if err := dependencies.Serve(context.Background(), *id, launch, in, out); err != nil {
		fmt.Fprintln(diagnostics, "farol backend:", err)
		return 1
	}
	return 0
}

// once is a path flag that knows how often it was given, so that a repeated or
// an empty one is refused rather than taken as the last or as absent.
type once struct {
	value string
	count int
}

func (o *once) String() string { return o.value }

func (o *once) Set(value string) error {
	o.value, o.count = value, o.count+1
	return nil
}

// identity reads a root identity: a canonical, non-zero, unsigned decimal.
func identity(value string) (uint64, bool) {
	number, err := strconv.ParseUint(value, 10, 64)
	return number, err == nil && strconv.FormatUint(number, 10) == value && number != 0
}
