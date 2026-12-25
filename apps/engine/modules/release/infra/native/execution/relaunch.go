package execution

import (
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	helperprocess "github.com/legrch/farol/apps/engine/modules/release/infra/native/process"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/protocol"
	"os"
	"slices"
)

var _ client.HelperRelaunchEffects = (*runtime)(nil)

func (r *runtime) SelfIdentity(ctx context.Context) (release.HelperSelfIdentity, error) {
	var self release.HelperSelfIdentity
	err := r.invoke(ctx, "launch:self", func(c context.Context) (result error) {
		if err := r.fence(c); err != nil {
			return err
		}
		if r.config.MeasureSelf == nil {
			return fail("launch_helper_identity", false, false, nil)
		}
		measured, err := r.config.MeasureSelf(c, r.until)
		if err != nil {
			return err
		}
		if measured.PID != int64(os.Getpid()) || measured.ProcessStart == "" {
			return fail("launch_helper_identity", false, false, nil)
		}
		r.self = measured
		self = r.self
		return r.fence(c)
	})
	if err != nil {
		return release.HelperSelfIdentity{}, err
	}
	return self, nil
}

func (r *runtime) LaunchTarget(ctx context.Context, self release.HelperSelfIdentity) error {
	return r.invoke(ctx, "launch:open", func(c context.Context) error {
		if self != r.self || self.PID != int64(os.Getpid()) || self.ProcessStart == "" || r.config.RelaunchArguments == nil {
			return fail("launch_helper_identity", false, false, nil)
		}
		open := r.config.open
		if open == nil {
			open = defaultOpen
		}
		verify := func(ctx context.Context, signatures bool) error {
			if err := r.fence(ctx); err != nil {
				return err
			}
			view, err := r.reader.ReadHelper(ctx)
			if err != nil {
				return err
			}
			if view == nil || view.Value == nil || view.Value.Operation != operation(r.config.Request) || view.Value.Phase != "launch_requested" {
				return fail("launch_phase", false, false, nil)
			}
			negative, err := r.launchImage(ctx, r.config.Request.Target, signatures)
			if err != nil {
				return err
			}
			if negative {
				return fail("tree_mismatch", false, false, nil)
			}
			return r.fence(ctx)
		}
		if err := verify(c, true); err != nil {
			return err
		}
		arguments, err := r.config.RelaunchArguments(c, self)
		if err != nil {
			return err
		}
		if !launchBound(r.config.Request, r.config.Files.SharedParent, arguments) {
			return fail("launch_image_unconfirmed", false, false, nil)
		}
		// The relaunch follows the Sparkle/Squirrel.Mac model: the image was
		// verified before install and again just above, LaunchServices starts
		// it, and a returned zero status is the end of the helper's work. No
		// process is looked up, measured or signalled afterwards.
		r.effected = true
		return open(c, r.until, newInstance(arguments), func(ctx context.Context) error { return verify(ctx, false) })
	})
}

// launchImage verifies that the permanent slot, which LaunchServices will
// actually open, holds build; with signatures also that its executables are
// signed.
func (r *runtime) launchImage(ctx context.Context, build release.HelperBuild, signatures bool) (bool, error) {
	location, err := r.location(client.EntryApp)
	if err != nil {
		return false, err
	}
	return r.image(ctx, location, build, func(*os.File, release.HelperIdentity) error {
		if !signatures {
			return nil
		}
		check := r.config.verifyExecutables
		if check == nil {
			check = defaultVerify
		}
		slot := r.config.Request.Home + "/Applications/Farol.app"
		if r.config.Files.SharedParent {
			slot = "/Applications/Farol.app"
		}
		return check(ctx, r.until, slot)
	})
}

// A desk build (pkg/trace) stands in for both on Linux.
var defaultOpen, defaultVerify = helperprocess.Open, helperprocess.VerifyExecutableSignatures

// newInstance asks LaunchServices for a new process. The launcher waiting for
// this helper still runs from the slot's bundle or the one swapped out of it:
// without -n LaunchServices may only activate it, drop the arguments and report
// success.
func newInstance(arguments []string) []string {
	return slices.Insert(slices.Clone(arguments), 1, "-n")
}

// launchBound requires the application path handed to /usr/bin/open to be the
// permanent slot this runtime verified. A capability that builds arguments
// cannot redirect the launch to another image.
// Like the reference helper, the
// launch is still by pathname; see the release helper-recovery reference.
func launchBound(request release.HelperRequest, shared bool, arguments []string) bool {
	if !helperprocess.ValidOpenArguments(arguments) || request.Home == "" {
		return false
	}
	if request.RelaunchPresentation == nil {
		if len(arguments) != 5 {
			return false
		}
	} else if *request.RelaunchPresentation != "sidecar-only" || len(arguments) != 7 {
		return false
	}
	expected := request.Home + "/Applications/Farol.app"
	if shared {
		expected = "/Applications/Farol.app"
	}
	return expected != "" && arguments[2] == expected
}

// LaunchPrevious never opens previous.app: rollback has restored the accepted
// source into the canonical absolute slot before this method is reachable.
func (r *runtime) LaunchPrevious(ctx context.Context) error {
	self, err := r.SelfIdentity(ctx)
	if err != nil {
		return err
	}
	return r.invoke(ctx, "launch:previous", func(c context.Context) error {
		verify := func(ctx context.Context) error {
			if err := r.fence(ctx); err != nil {
				return err
			}
			view, err := r.reader.ReadHelper(ctx)
			if err != nil {
				return err
			}
			if view == nil || view.Value == nil || view.Value.Operation != operation(r.config.Request) || view.Value.Phase != "rollback_launch_requested" {
				return fail("launch_phase", false, false, nil)
			}
			negative, err := r.tree(ctx, client.EntryApp, r.config.Request.Source)
			if err != nil {
				return err
			}
			if negative {
				return fail("tree_mismatch", false, false, nil)
			}
			return nil
		}
		if err := verify(c); err != nil {
			return err
		}
		arguments, err := r.previousArguments(self)
		if err != nil {
			return err
		}
		open := r.config.open
		if open == nil {
			open = defaultOpen
		}
		return open(c, r.until, newInstance(arguments), verify)
	})
}

// previousArguments launches the accepted source from the permanent slot with
// the hint of a completed rollback.
func (r *runtime) previousArguments(self release.HelperSelfIdentity) ([]string, error) {
	hint, err := (protocol.JSONCodec{}).Relaunch(client.HelperRelaunchHint{OperationID: r.config.Request.OperationID, Action: r.config.Request.Action, Phase: "rollback_completed", BuildID: r.config.Request.Source.BuildID, Helper: self})
	if err != nil {
		return nil, err
	}
	app := r.config.Request.Home + "/Applications/Farol.app"
	if r.config.Files.SharedParent {
		app = "/Applications/Farol.app"
	}
	arguments := []string{"/usr/bin/open", "-a", app, "--args", "--farol-installed-update-relaunch=" + string(hint)}
	if mode := r.config.Request.RelaunchPresentation; mode != nil {
		if *mode != "sidecar-only" {
			return nil, fail("launch_image_unconfirmed", false, false, nil)
		}
		arguments = append(arguments, "--preview-window-mode=secondary-visible", "--sidecar-display-only")
	}
	return arguments, nil
}

// noJournal is the reader of a scope that records nothing.
type noJournal struct{}

func (noJournal) ReadHelper(context.Context) (*release.JournalView, error) {
	return nil, fail("internal", true, false, nil)
}

// Reopen launches the build a stopped helper left in the permanent slot: once,
// after verifying it there. It neither reads nor writes the journal, so
// startup settles the operation as it would after any interrupted helper.
func Reopen(ctx context.Context, config Config, build release.HelperBuild) error {
	return reopen(ctx, config, config.Files.Reverify, build)
}

func reopen(ctx context.Context, config Config, routes func(context.Context) error, build release.HelperBuild) error {
	return withReader(ctx, config, noJournal{}, routes, func(native client.HelperRecoveryRuntime) error {
		r := native.(*runtime)
		self, err := r.SelfIdentity(ctx)
		if err != nil {
			return err
		}
		return r.invoke(ctx, "launch:installed", func(c context.Context) error {
			verify := func(ctx context.Context, signatures bool) error {
				if err := r.fence(ctx); err != nil {
					return err
				}
				negative, err := r.launchImage(ctx, build, signatures)
				if err != nil {
					return err
				}
				if negative {
					return fail("tree_mismatch", false, false, nil)
				}
				return r.fence(ctx)
			}
			// A target this apply installed has not run yet, so it gets the
			// check of a first launch.
			if err := verify(c, r.config.Request.Action == "apply" && build == r.config.Request.Target); err != nil {
				return err
			}
			// The source runs where a rollback would have put it back; a target,
			// installed by an apply or left by a rollback that never began, runs
			// as a completed update.
			var arguments []string
			if build == r.config.Request.Source {
				arguments, err = r.previousArguments(self)
			} else if r.config.RelaunchArguments == nil {
				err = fail("launch_helper_identity", false, false, nil)
			} else {
				arguments, err = r.config.RelaunchArguments(c, self)
			}
			if err != nil {
				return err
			}
			if !launchBound(r.config.Request, r.config.Files.SharedParent, arguments) {
				return fail("launch_image_unconfirmed", false, false, nil)
			}
			open := r.config.open
			if open == nil {
				open = defaultOpen
			}
			r.effected = true
			return open(c, r.until, newInstance(arguments), func(ctx context.Context) error { return verify(ctx, false) })
		})
	})
}
