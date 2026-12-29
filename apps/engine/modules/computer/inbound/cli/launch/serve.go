package launch

import (
	"context"
	"flag"
	"fmt"
	"io"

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
	id := flags.String("profile", "", "exact backend profile ID of a start without a state directory")
	owner := flags.String("owner", "", "trusted current owner identity")
	computer := flags.String("computer", "", "trusted current Computer identity; empty takes the one the profile or the settings record, else a new one")
	home := flags.String("home", "", "explicit independent selected HOME")
	startupMode := flags.String("startup-mode", "normal", "normal runtime or fresh start")
	hostLifetime := flags.String("host-lifetime", "", "trusted initiating host lifetime")
	previousDrain := flags.Bool("previous-host-drain-confirmed", false, "trusted exact-profile previous host drain witness; never inferred from journal")
	childLaunch := flags.String("child-launch", "", "exact child launch identity")
	shellFD := flags.Int("shell-support-fd", 0, "optional inherited trusted Shell metadata descriptor; only 3 is supported")
	var build, override, account once
	flags.Var(&build, "build-environment", "trusted desktop build channel")
	flags.Var(&override, "codex-config", "absolute configuration file for a test launch")
	flags.Var(&account, "account-home", "account home where it differs from the native home")
	var state once
	flags.Var(&state, "state-directory", "private state directory, whose native profile this engine opens and makes")
	var codexReadHost, codexReadTemp F
	flags.Var(P(&codexReadHost), "codex-read-host", "optional trusted selected Codex host slot; requires codex-read-temp")
	flags.Var(P(&codexReadTemp), "codex-read-temp", "exact canonical trusted temp parent for the optional Codex read selection")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 {
		return 2
	}
	// A state directory is what makes a start native, and it names the profile
	// itself. Given at all, it is one absolute, clean path.
	native := state.count != 0
	if !build.optional() || !override.optional() || !account.optional() ||
		!validModel(native, build.value, override.value, account.value) {
		return 2
	}
	if native && (state.count != 1 || *id != "" || !profile.ValidPath(state.value)) {
		return 2
	}
	if !native && (*id == "" || *owner != "" || *computer != "" || *home != "" || *hostLifetime != "" || *childLaunch != "" || *previousDrain || *shellFD != 0) {
		return 2
	}
	if (*startupMode != "normal" && *startupMode != "fresh") || (*shellFD != 0 && *shellFD != shellDescriptor) {
		return 2
	}
	codexRead, err := dependencies.DecodeRead(codexReadHost, codexReadTemp, native)
	if err != nil {
		fmt.Fprintln(diagnostics, err)
		return 2
	}
	if *startupMode == "fresh" && (!native || *hostLifetime == "" || *childLaunch == "" || *previousDrain) {
		return 2
	}
	// The Shell payload is taken before the profile is opened, so that the
	// launcher's write completes whatever the opening answers.
	var payload []byte
	if *shellFD == shellDescriptor {
		if payload, err = shellPayload(descriptor, dependencies.ShellLimit); err != nil {
			fmt.Fprintln(diagnostics, err)
			return 2
		}
	}
	// The desktop may be gone with both ends of its pipe. A reply or the
	// diagnostic line then fails as a write and does not end the process before
	// serve has saved and closed what it owns.
	defer pipe.BrokenPipeIsAnError()()
	var launch *Launch[R, S]
	if native {
		launch = &Launch[R, S]{
			OwnerID: *owner, ComputerID: *computer, Home: *home,
			BuildEnvironment: build.value, CodexConfig: override.value, AccountHome: account.value,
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
	if payload != nil && launch.SettingsMutations {
		if launch.Shell, err = decodeShell(dependencies, payload, *launch); err != nil {
			fmt.Fprintln(diagnostics, err)
			return 2
		}
	}
	if native {
		if err := profile.Admit(launch.Profile); err != nil {
			return refuse(dependencies.Refuse, err, in, out, diagnostics)
		}
	}
	if err := dependencies.Serve(context.Background(), *id, launch, in, out); err != nil {
		fmt.Fprintln(diagnostics, "farol backend:", err)
		return 1
	}
	return 0
}

// refuse says why the profile of this start cannot be served. The desktop shows
// the reason its handshake is answered with.
func refuse(answer func(io.Reader, io.Writer, string) error, reason error, in io.Reader, out io.Writer, diagnostics io.Writer) int {
	fmt.Fprintln(diagnostics, "farol backend:", reason)
	_ = answer(in, out, reason.Error())
	return 1
}

// open opens the profile of the launch's state directory. What can be refused
// without the profile is refused before anything is made there, and a newer
// build's profile before all of it. Mutation storage is bound to one host and
// one child of it, so a launch that names none gets no guarded mutations and no
// Shell; the settings document is written without one.
func open[R Read, S any](launch *Launch[R, S], valid func(string) bool, saved func(string) (string, error)) error {
	if err := profile.RefuseNewer(launch.StateDirectory); err != nil {
		return err
	}
	if err := launch.Arguments(valid); err != nil {
		return err
	}
	if err := profile.AdmitHome(launch.Home); err != nil {
		return err
	}
	computer, err := computerOf(launch.ComputerID, launch.StateDirectory, saved)
	if err != nil {
		return err
	}
	launch.ComputerID = computer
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

// computerOf is the one Computer of a state directory. The one named to this
// start, the profile's marker and the saved settings agree wherever they name
// one; only where none does is a new one made. A document that cannot be read is
// refused, never taken to name none.
func computerOf(named, directory string, saved func(string) (string, error)) (string, error) {
	document, err := saved(directory)
	if err != nil {
		return "", profile.Fail(profile.Storage)
	}
	held := profile.Recorded(directory)
	if held == "" {
		held = document
	}
	if document != "" && document != held || named != "" && held != "" && named != held {
		return "", profile.Fail(profile.Storage)
	}
	switch {
	case held != "":
		return held, nil
	case named == "":
		return profile.NewID(), nil
	case !profile.ValidNewID(named):
		return "", profile.Fail(profile.Invalid)
	}
	return named, nil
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

func (o once) optional() bool { return o.count == 0 || o.count == 1 && o.value != "" }
