package launch

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/legrch/netgex/command"

	profilesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/profile"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/profile"
	"github.com/legrch/farol/pkg/pipe"
	nativeprofile "github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/pkg/progress"
)

// Name is the exact first argument that selects the command.
const Name = "serve"

// Flag is the value of one Codex read flag: a value of type F that the flag
// package fills through its pointer. The Task module owns how it counts.
type Flag[F any] interface {
	*F
	flag.Value
}

// Profiles inspects and opens the profile selected at launch.
type Profiles interface {
	InspectProfile(context.Context, profilesvc.InspectProfileQuery) (*profilesvc.InspectProfileResult, error)
	OpenProfile(context.Context, profilesvc.OpenProfileCommand) (*profilesvc.OpenProfileResult, error)
}

// Deps are what the command needs from its caller.
type Deps[F any, P Flag[F], R Read, S any] struct {
	// DecodeRead takes the two Codex read flags as one optional pair. native
	// reports whether a state directory was named. Its error text is the
	// diagnostic line.
	DecodeRead func(host, temp F, native bool) (R, error)
	// DecodeShell turns the inherited payload into the launch's Shell selection.
	DecodeShell func(raw []byte, launch Launch[R, S]) (S, error)
	// ShellLimit bounds the inherited Shell payload in bytes.
	ShellLimit int64
	// Profiles answers what opens the profile of a state directory. Only a
	// launch or a check that needs one asks it.
	Profiles func() Profiles
	// Identifier accepts an identifier as the desktop wire does.
	Identifier func(string) bool
	// Refuse answers the peer's handshake with why no profile is served.
	Refuse func(in io.Reader, out io.Writer, code string) error
	// Serve serves one profile until it ends; launch is nil without a state
	// directory.
	Serve func(ctx context.Context, profileID string, launch *Launch[R, S], in io.ReadCloser, out io.WriteCloser) error
	// Check serves the handshake of a start that only checked the settings,
	// until the peer closes its end.
	Check func(ctx context.Context, profileID string, in io.ReadCloser, out io.WriteCloser) error
}

// New returns the serve command. Flag errors exit 2 without a handshake.
// Inconsistent launch options also exit 2 and answer the handshake. Diagnostics
// stay on stderr. Descriptor 3 is read only after the flag checks and only
// when requested. A server failure exits 1, a clean stop 0.
func New[F any, P Flag[F], R Read, S any](dependencies Deps[F, P, R, S]) command.Command {
	return command.Command{
		Name: Name,
		Run: func(args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
			return serve(telling(dependencies, diagnostics), shellDescriptor, args, in, out, diagnostics)
		},
	}
}

// telling serves under a context whose long reads are reported on the
// diagnostics, so that the desktop waits for a start that still reads its
// history. A desktop that does not know the line leaves it unread.
func telling[F any, P Flag[F], R Read, S any](dependencies Deps[F, P, R, S], diagnostics io.Writer) Deps[F, P, R, S] {
	next := dependencies.Serve
	dependencies.Serve = func(ctx context.Context, profileID string, launch *Launch[R, S], in io.ReadCloser, out io.WriteCloser) error {
		return next(progress.To(ctx, diagnostics), profileID, launch, in, out)
	}
	return dependencies
}

// serve takes the descriptor the Shell payload is read from; the flag that asks
// for it names only 3.
func serve[F any, P Flag[F], R Read, S any](dependencies Deps[F, P, R, S], descriptor int, args []string, in io.ReadCloser, out io.WriteCloser, diagnostics io.Writer) int {
	defer pipe.BrokenPipeIsAnError()()
	invalid := func() int {
		_ = dependencies.Refuse(in, out, nativeprofile.Invalid.Error())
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
	if native && (state.count != 1 || *id != "" || !nativeprofile.ValidPath(state.value)) {
		return invalid()
	}
	if !native && (*id == "" || *owner != "" || *computer != "" || *home != "" || *hostLifetime != "" || *childLaunch != "" || *previousDrain || *shellFD != 0) {
		return invalid()
	}
	if !native && !dependencies.Identifier(*id) {
		fmt.Fprintln(diagnostics, "farol backend: invalid Identity")
		_ = dependencies.Refuse(in, out, nativeprofile.Invalid.Error())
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
	// A successful check answers the handshake and ends the start there.
	if check.count != 0 {
		if check.count != 1 || native || *id != "settings-check" || !nativeprofile.ValidPath(check.value) {
			return invalid()
		}
		if _, err := dependencies.Profiles().InspectProfile(context.Background(), profilesvc.InspectProfileQuery{StateDirectory: check.value}); err != nil {
			return refuse(dependencies.Refuse, err, in, out, diagnostics)
		}
		return ended(dependencies.Refuse, dependencies.Check(context.Background(), *id, in, out), in, out, diagnostics)
	}
	var launch *Launch[R, S]
	if native {
		launch = &Launch[R, S]{
			OwnerID:                    *owner,
			ComputerID:                 *computer,
			Home:                       *home,
			BuildEnvironment:           build.value,
			AccountHome:                account.value,
			StartupMode:                *startupMode,
			HostLifetimeID:             *hostLifetime,
			ChildLaunchID:              *childLaunch,
			PreviousHostDrainConfirmed: *previousDrain,
			CodexRead:                  codexRead,
			StateDirectory:             state.value,
		}
		if err := open(launch, dependencies.Identifier, dependencies.Profiles()); err != nil {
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
		if err := nativeprofile.Admit(launch.Profile); err != nil {
			return refuse(dependencies.Refuse, err, in, out, diagnostics)
		}
	}
	return ended(dependencies.Refuse, dependencies.Serve(context.Background(), *id, launch, in, out), in, out, diagnostics)
}

// ended is the exit code of a served connection. A failed opening also answers
// the handshake with its code.
func ended(answer func(io.Reader, io.Writer, string) error, err error, in io.Reader, out io.Writer, diagnostics io.Writer) int {
	if err == nil {
		return 0
	}
	var rejected *openingFailure
	if errors.As(err, &rejected) {
		_ = answer(in, out, rejected.code)
	}
	fmt.Fprintln(diagnostics, "farol backend:", err)
	return 1
}

// refuse says why the profile of this start cannot be served. The desktop shows
// the reason its handshake is answered with.
func refuse(answer func(io.Reader, io.Writer, string) error, reason error, in io.Reader, out io.Writer, diagnostics io.Writer) int {
	fmt.Fprintln(diagnostics, "farol backend:", reason)
	_ = answer(in, out, refusalCode(reason))
	return 1
}

// open maps the launch onto the opening of its profile and the answer back.
func open[R Read, S any](launch *Launch[R, S], valid func(string) bool, profiles Profiles) error {
	opened, err := profiles.OpenProfile(context.Background(), profilesvc.OpenProfileCommand{
		StateDirectory: launch.StateDirectory,
		ComputerID:     launch.ComputerID,
		Home:           launch.Home,
		HostLifetimeID: launch.HostLifetimeID,
		Valid:          launch.Arguments(valid) == nil,
	})
	if err != nil {
		return err
	}
	launch.Profile, launch.ComputerID, launch.StoreMode = binding(opened.Binding), opened.ComputerID, opened.StoreMode
	launch.SavedSettings, launch.SettingsMutations = opened.SavedSettings, opened.SettingsMutations
	return nil
}

// binding is the opened profile's binding as the kit takes it.
func binding(b profile.Binding) nativeprofile.Binding {
	return nativeprofile.Binding{
		ProfileID: b.ProfileID,
		Root:      b.Root,
		Device:    b.Device,
		Inode:     b.Inode,
	}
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
