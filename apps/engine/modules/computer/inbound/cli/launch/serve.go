package launch

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/legrch/farol/pkg/pipe"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/progress"
	"github.com/legrch/netgex/command"
)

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
	// reports whether a state directory was named. Its error text is the
	// diagnostic line.
	DecodeRead func(host, temp F, native bool) (R, error)
	// DecodeShell turns the inherited payload into the launch's Shell selection.
	DecodeShell func(raw []byte, launch Launch[R, S]) (S, error)
	// ShellLimit bounds the inherited Shell payload in bytes.
	ShellLimit int64
	// Computer is the Computer the saved settings document of a state directory
	// names, or none where no document is saved. It only reads.
	Computer func(stateDirectory string) (string, error)
	// Identifier accepts an identifier as the desktop wire does.
	Identifier func(string) bool
	// Refuse answers the peer's handshake with why no profile is served.
	Refuse func(in io.Reader, out io.Writer, code string) error
	// Serve serves one profile until it ends; launch is nil without a state
	// directory.
	Serve func(ctx context.Context, profileID string, launch *Launch[R, S], in io.ReadCloser, out io.WriteCloser) error
}

// New returns the serve command. Flag errors exit 2 without a handshake.
// Inconsistent launch options also exit 2 and answer the handshake. Diagnostics
// stay on stderr. Descriptor 3 is read only after the flag checks and only
// when requested. A server failure exits 1, a clean stop 0.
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
	defer pipe.BrokenPipeIsAnError()()
	invalid := func() int {
		_ = dependencies.Refuse(in, out, profile.Invalid.Error())
		return 2
	}
	flags := flag.NewFlagSet(Name, flag.ContinueOnError)
	flags.SetOutput(diagnostics)
	var check once
	flags.Var(&check, "check-settings", "check saved settings before recovery without opening a native profile")
	id := flags.String("profile", "", "exact backend profile ID of a start without a state directory")
	owner := flags.String("owner", "", "trusted current owner identity")
	computer := flags.String("computer", "", "trusted current Computer identity; empty takes the one the profile or the settings record, else a new one")
	home := flags.String("home", "", "explicit independent selected HOME")
	startupMode := flags.String("startup-mode", "normal", "normal runtime or fresh start")
	hostLifetime := flags.String("host-lifetime", "", "trusted initiating host lifetime")
	previousDrain := flags.Bool("previous-host-drain-confirmed", false, "trusted exact-profile previous host drain witness; never inferred from journal")
	childLaunch := flags.String("child-launch", "", "exact child launch identity")
	shellFD := flags.Int("shell-support-fd", 0, "optional inherited trusted Shell metadata descriptor; only 3 is supported")
	var build, account once
	flags.Var(&build, "build-environment", "trusted desktop build channel")
	flags.Var(&account, "account-home", "account home where it differs from the native home")
	var state once
	flags.Var(&state, "state-directory", "private state directory, whose native profile this engine opens and makes")
	var codexReadHost, codexReadTemp F
	flags.Var(P(&codexReadHost), "codex-read-host", "optional trusted Codex host slot of the coding tasks; requires codex-read-temp")
	flags.Var(P(&codexReadTemp), "codex-read-temp", "exact canonical trusted temp parent for the Codex host slot of the coding tasks")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		return invalid()
	}
	// A state directory is what makes a start native, and it names the profile
	// itself. Given at all, it is one absolute, clean path.
	native := state.count != 0
	if !build.optional() || !account.optional() ||
		!validModel(native, build.value, account.value) {
		return invalid()
	}
	if native && (state.count != 1 || *id != "" || !profile.ValidPath(state.value)) {
		return invalid()
	}
	if !native && (*id == "" || *owner != "" || *computer != "" || *home != "" || *hostLifetime != "" || *childLaunch != "" || *previousDrain || *shellFD != 0) {
		return invalid()
	}
	if !native && !dependencies.Identifier(*id) {
		fmt.Fprintln(diagnostics, "farol backend: invalid Identity")
		_ = dependencies.Refuse(in, out, profile.Invalid.Error())
		return 1
	}
	if (*startupMode != "normal" && *startupMode != "fresh") || (*shellFD != 0 && *shellFD != shellDescriptor) {
		return invalid()
	}
	codexRead, err := dependencies.DecodeRead(codexReadHost, codexReadTemp, native)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return invalid()
	}
	if *startupMode == "fresh" && (!native || *hostLifetime == "" || *childLaunch == "" || *previousDrain) {
		return invalid()
	}
	// The Shell payload is taken before the profile is opened, so that the
	// launcher's write completes whatever the opening answers.
	var payload []byte
	if *shellFD == shellDescriptor {
		if payload, err = shellPayload(descriptor, dependencies.ShellLimit); err != nil {
			fmt.Fprintln(diagnostics, err)
			return invalid()
		}
	}
	// Inspect the profile and settings before crash history moves.
	// A successful check serves the ordinary profile-free handshake.
	if check.count != 0 {
		if check.count != 1 || native || *id != "settings-check" || !profile.ValidPath(check.value) {
			return invalid()
		}
		if _, _, err := inspect(check.value, dependencies.Computer, nil); err != nil {
			return refuse(dependencies.Refuse, err, in, out, diagnostics)
		}
	}
	var launch *Launch[R, S]
	if native {
		launch = &Launch[R, S]{
			OwnerID: *owner, ComputerID: *computer, Home: *home,
			BuildEnvironment: build.value, AccountHome: account.value,
			StartupMode:    *startupMode,
			HostLifetimeID: *hostLifetime, ChildLaunchID: *childLaunch, PreviousHostDrainConfirmed: *previousDrain,
			CodexRead: codexRead, StateDirectory: state.value,
		}
		if err := open(launch, dependencies.Identifier, dependencies.Computer); err != nil {
			return refuse(dependencies.Refuse, err, in, out, diagnostics)
		}
		*id = launch.Profile.ProfileID
	}
	// A profile without mutation storage has no Shell; its payload is dropped.
	if payload != nil && launch != nil && launch.SettingsMutations {
		if launch.Shell, err = decodeShell(dependencies, payload, *launch); err != nil {
			fmt.Fprintln(diagnostics, err)
			return invalid()
		}
	}
	if native {
		if err := profile.Admit(launch.Profile); err != nil {
			return refuse(dependencies.Refuse, err, in, out, diagnostics)
		}
	}
	if err := dependencies.Serve(context.Background(), *id, launch, in, out); err != nil {
		var rejected *openingFailure
		if errors.As(err, &rejected) {
			_ = dependencies.Refuse(in, out, rejected.code)
		}
		fmt.Fprintln(diagnostics, "farol backend:", err)
		return 1
	}
	return 0
}

// refuse says why the profile of this start cannot be served. The desktop shows
// the reason its handshake is answered with.
func refuse(answer func(io.Reader, io.Writer, string) error, reason error, in io.Reader, out io.Writer, diagnostics io.Writer) int {
	fmt.Fprintln(diagnostics, "farol backend:", reason)
	_ = answer(in, out, refusalCode(reason))
	return 1
}

// open opens the profile of the launch's state directory. What can be refused
// without the profile is refused before anything is made there, and a newer
// build's profile before all of it. Mutation storage is bound to one host and
// one child of it, so a launch that names none gets no guarded mutations and no
// Shell; the settings document is written without one.
func open[R Read, S any](launch *Launch[R, S], valid func(string) bool, saved func(string) (string, error)) error {
	computer, recorded, err := inspect(launch.StateDirectory, saved, func() error {
		if err := launch.Arguments(valid); err != nil {
			return err
		}
		return profile.AdmitHome(launch.Home)
	})
	if err != nil {
		return err
	}
	launch.SavedSettings = recorded
	if launch.ComputerID != "" && computer != "" && launch.ComputerID != computer {
		return errComputerMismatch
	}
	if computer != "" {
		launch.ComputerID = computer
	} else if launch.ComputerID == "" {
		launch.ComputerID = profile.NewID()
	} else if !profile.ValidNewID(launch.ComputerID) {
		return profile.Fail(profile.Invalid)
	}
	opened, err := profile.Open(launch.StateDirectory, launch.ComputerID)
	if err != nil {
		return err
	}
	launch.Profile = opened.Binding
	launch.StoreMode = "open"
	if opened.Create {
		launch.StoreMode = "create"
	}
	launch.SettingsMutations = opened.Mutations && launch.HostLifetimeID != ""
	return nil
}

// inspect reads the recorded Computer and whether settings were saved. Only
// a native launch has arguments to check. A newer profile takes precedence.
func inspect(directory string, saved func(string) (string, error), validate func() error) (string, bool, error) {
	if err := profile.RefuseNewer(directory); err != nil {
		return "", false, err
	}
	if validate != nil {
		if err := validate(); err != nil {
			return "", false, err
		}
	}
	document, err := saved(directory)
	if errors.Is(err, os.ErrNotExist) {
		return "", false, profile.Fail(profile.Storage)
	}
	if err != nil {
		return "", false, documentFailure(err)
	}
	held := profile.Recorded(directory)
	if held == "" {
		held = document
	}
	if document != "" && document != held {
		return "", false, errComputerMismatch
	}
	return held, document != "", nil
}

// once is a flag that knows how often it was given, so that a repeated or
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

func (o once) optional() bool {
	return o.count == 0 || o.count == 1 && o.value != ""
}
