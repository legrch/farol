package process

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"syscall"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	processdomain "github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// Internal doubles exercise the native measurement sequence without IO/launch.
// These ports neither select nor grant authority.
type directoryFacts struct {
	identity authority.RootIdentity
	mode     os.FileMode
	uid      int
}
type directoryPin interface {
	io.Closer
	inspect(namedPath string) (directoryFacts, error)
	openDirectory(relativePath string) (directoryPin, error)
}
type executableMeasurement interface {
	io.Closer
	recheck(context.Context) error
}
type launchFilesystem interface {
	resolve(string) (string, error)
	openDirectory(string) (directoryPin, error)
	pinExecutable(context.Context, ExecutablePin) (executableMeasurement, error)
	effectiveUID() int
}

// launchMeasurement is owned serially by the original dispatch attempt.
type launchMeasurement interface {
	Recheck(context.Context) error
	Close()
}

func measureRetainedLaunch(ctx context.Context, command Command, launch *confinedLaunch) (launchMeasurement, error) {
	measurement, err := retainLaunch(ctx, command, launch)
	if err != nil {
		return nil, err
	}
	return measurement, nil
}

// retainedLaunchMeasurement is invocation-owned and used serially. Its observations
// grant no lease authority and are snapshots, not continuous kernel proof. Recheck
// keeps base descriptors pinned. The separate mutable installed-runtime class
// re-observes its frozen paths without refreshing its plan or authority. Any
// failure consumes and closes this measurement.
type retainedLaunchMeasurement struct {
	context      context.Context
	fs           launchFilesystem
	pins         []io.Closer
	executables  []executableMeasurement
	runtimeFiles []executableMeasurement
	directories  []directoryCheck
	hostRuntime  *HostRuntimePlan
	closed       bool
}
type directoryCheck struct {
	pin            directoryPin
	path           string
	identity       authority.RootIdentity
	private        bool
	protected      bool
	protectedFacts directoryFacts
	reason         processdomain.NativeRefusalReason
}

func (m *retainedLaunchMeasurement) Close() {
	if m == nil || m.closed {
		return
	}
	m.closed = true
	for i := len(m.pins) - 1; i >= 0; i-- {
		_ = m.pins[i].Close()
	}
}
func (m *retainedLaunchMeasurement) checkDirectory(ctx context.Context, c directoryCheck) bool {
	if ctx.Err() != nil || m.context.Err() != nil {
		return false
	}
	resolved, err := m.fs.resolve(c.path)
	if err != nil || resolved != c.path {
		return false
	}
	facts, err := c.pin.inspect(c.path)
	return err == nil && ctx.Err() == nil && m.context.Err() == nil &&
		facts.mode.IsDir() && facts.mode&os.ModeSymlink == 0 &&
		facts.identity == c.identity && c.identity.Device != "" && c.identity.Inode != "" &&
		(!c.private || (facts.mode.Perm() == 0700 && facts.uid == m.fs.effectiveUID())) &&
		(!c.protected || (facts == c.protectedFacts && facts.mode.Perm()&0022 == 0 && (facts.uid == 0 || facts.uid == m.fs.effectiveUID())))
}
func (m *retainedLaunchMeasurement) Recheck(ctx context.Context) error {
	refuse := func(reason processdomain.NativeRefusalReason) error { m.Close(); return refusalAt(nil, reason) }
	if m == nil || m.closed || ctx == nil || ctx.Err() != nil || m.context == nil || m.context.Err() != nil {
		return refuse(processdomain.RefusalAdmissionPolicy)
	}
	// A new caller context cannot renew the original measurement lifetime.
	bounded, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.context, cancel)
	defer stop()
	defer cancel()
	if m.hostRuntime != nil {
		reader, ok := m.fs.(interface {
			checkHostRuntime(context.Context, *HostRuntimePlan) error
		})
		if !ok || reader.checkHostRuntime(bounded, m.hostRuntime) != nil {
			return refuse(processdomain.RefusalRuntimeIntegrity)
		}
	}
	for _, pin := range m.executables {
		if bounded.Err() != nil || m.context.Err() != nil || pin.recheck(bounded) != nil {
			return refuse(processdomain.RefusalExecutableIntegrity)
		}
	}
	for _, pin := range m.runtimeFiles {
		if bounded.Err() != nil || m.context.Err() != nil || pin.recheck(bounded) != nil {
			return refuse(processdomain.RefusalRuntimeIntegrity)
		}
	}
	for _, c := range m.directories {
		if !m.checkDirectory(bounded, c) {
			return refuse(c.reason)
		}
	}
	if bounded.Err() != nil || m.context.Err() != nil {
		return refuse(processdomain.RefusalAdmissionPolicy)
	}
	return nil
}

// Compatibility for the existing dispatch callers: retain exactly the same
// lifetime without adding a release join or changing authority checks.
func measureLaunchFiles(ctx context.Context, command Command, launch *confinedLaunch, fs launchFilesystem) (func(), error) {
	measurement, err := retainLaunchFiles(ctx, command, launch, fs)
	if err != nil {
		return nil, err
	}
	return measurement.Close, nil
}

func retainLaunchFiles(ctx context.Context, command Command, launch *confinedLaunch, fs launchFilesystem) (*retainedLaunchMeasurement, error) {
	refuse := func() (*retainedLaunchMeasurement, error) {
		return nil, refusalAt(nil, processdomain.RefusalDirectoryPolicy)
	}
	if ctx == nil || ctx.Err() != nil || launch == nil || fs == nil {
		return refuse()
	}
	measurement := &retainedLaunchMeasurement{context: ctx, fs: fs, hostRuntime: cloneHostRuntime(launch.hostRuntime)}
	retained := false
	defer func() {
		if !retained {
			measurement.Close()
		}
	}()
	// Include partial handles even on error so every failure releases them.
	for _, executable := range launch.pins {
		if ctx.Err() != nil {
			return refuse()
		}
		pin, err := fs.pinExecutable(ctx, executable)
		if pin != nil {
			measurement.pins = append(measurement.pins, pin)
		}
		if err != nil || pin == nil {
			return nil, refusalAt(err, processdomain.RefusalExecutableIntegrity)
		}
		measurement.executables = append(measurement.executables, pin)
	}
	if launch.gitRuntimeResources != nil {
		reader, ok := fs.(interface {
			pinGitRuntimeFile(context.Context, ExecutablePin) (executableMeasurement, error)
		})
		if !ok {
			return nil, refusalAt(nil, processdomain.RefusalRuntimeIntegrity)
		}
		if launch.gitRuntimeResources.Python != nil {
			reader, ok := fs.(interface {
				pinPythonAlias(context.Context) (executableMeasurement, error)
			})
			if !ok {
				return nil, refusalAt(nil, processdomain.RefusalRuntimeIntegrity)
			}
			pin, err := reader.pinPythonAlias(ctx)
			if pin != nil {
				measurement.pins = append(measurement.pins, pin)
			}
			if err != nil || pin == nil {
				return nil, refusalAt(nil, processdomain.RefusalRuntimeIntegrity)
			}
			measurement.runtimeFiles = append(measurement.runtimeFiles, pin)
		}
		for _, selected := range launch.gitRuntimeResources.resourceFiles() {
			pin, err := reader.pinGitRuntimeFile(ctx, selected)
			if pin != nil {
				measurement.pins = append(measurement.pins, pin)
			}
			if err != nil || pin == nil {
				return nil, refusalAt(nil, processdomain.RefusalRuntimeIntegrity)
			}
			measurement.runtimeFiles = append(measurement.runtimeFiles, pin)
		}
	}
	add := func(path string, identity authority.RootIdentity, private bool, parent directoryPin, relative string, reason processdomain.NativeRefusalReason) directoryPin {
		if ctx.Err() != nil || !absolutePolicyPath(path) {
			return nil
		}
		var pin directoryPin
		var err error
		if parent == nil {
			pin, err = fs.openDirectory(path)
		} else {
			pin, err = parent.openDirectory(relative)
		}
		if pin != nil {
			measurement.pins = append(measurement.pins, pin)
		}
		if err != nil || pin == nil {
			return nil
		}
		// Subdirectories have no separately approved identity: capture their
		// descriptor identity from the measured approved ancestor.
		if identity == (authority.RootIdentity{}) {
			facts, inspectErr := pin.inspect(path)
			if inspectErr != nil {
				return nil
			}
			identity = facts.identity
		}
		c := directoryCheck{pin: pin, path: path, identity: identity, private: private, reason: reason,
			protected: (launch.protectedBundle != nil && path == launch.protectedBundle.Path) || (launch.protectedState != nil && path == launch.protectedState.Path)}
		if c.protected {
			facts, err := pin.inspect(path)
			if err != nil {
				return nil
			}
			c.protectedFacts = facts
		}
		if !measurement.checkDirectory(ctx, c) {
			return nil
		}
		measurement.directories = append(measurement.directories, c)
		return pin
	}
	if command.RootIdentity.Device == "" || command.RootIdentity.Inode == "" || launch.scratchIdentity.Device == "" || launch.scratchIdentity.Inode == "" {
		return refuse()
	}
	// Path-bound approval (owner decision 2026-11-22): command.RootIdentity
	// is the live witness measured when this command was prepared, so a
	// replacement since preparation refuses here and at the watchdog release.
	root := add(command.Root, command.RootIdentity, false, nil, "", processdomain.RefusalWorkspaceRootIdentity)
	if root == nil {
		return nil, refusalAt(nil, processdomain.RefusalWorkspaceRootIdentity)
	}
	if !insidePolicy(command.Root, command.Cwd) {
		return nil, refusalAt(nil, processdomain.RefusalCwdFence)
	}
	relative, err := filepath.Rel(command.Root, command.Cwd)
	if err != nil || add(command.Cwd, authority.RootIdentity{}, false, root, relative, processdomain.RefusalCwdFence) == nil {
		return nil, refusalAt(nil, processdomain.RefusalCwdFence)
	}
	if add(launch.scratch, launch.scratchIdentity, true, nil, "", processdomain.RefusalDirectoryPolicy) == nil {
		return refuse()
	}
	if launch.protectedBundle != nil {
		bundle := *launch.protectedBundle
		if !validProtectedBundle(&bundle) || comparableOverlap(bundle.Path, launch.scratch) ||
			add(bundle.Path, bundle.Identity, false, nil, "", processdomain.RefusalDirectoryPolicy) == nil {
			return refuse()
		}
	}
	if launch.protectedState != nil {
		state := *launch.protectedState
		if !validProtectedBundle(&state) || comparableOverlap(state.Path, launch.scratch) ||
			add(state.Path, state.Identity, true, nil, "", processdomain.RefusalDirectoryPolicy) == nil {
			return refuse()
		}
	}
	if launch.gitRuntimeResources != nil {
		for _, selected := range launch.gitRuntimeResources.resourceDirectories() {
			pin := add(selected.Path, authority.RootIdentity{}, false, nil, "", processdomain.RefusalRuntimeIntegrity)
			if pin == nil {
				return refuse()
			}
			facts, err := pin.inspect(selected.Path)
			if err != nil || facts.uid != 0 || facts.mode.Perm()&0022 != 0 {
				return refuse()
			}
			check := &measurement.directories[len(measurement.directories)-1]
			check.protected, check.protectedFacts = true, facts
			if !measurement.checkDirectory(ctx, *check) {
				return refuse()
			}
		}
	}
	approvedPins := map[string]directoryPin{}
	for _, binding := range launch.roots {
		if !absolutePolicyPath(binding.ApprovedRoot) || !absolutePolicyPath(binding.ScopeRoot) ||
			!insidePolicy(binding.ApprovedRoot, binding.ScopeRoot) || binding.RootIdentity.Device == "" || binding.RootIdentity.Inode == "" {
			return refuse()
		}
		approved := add(binding.ApprovedRoot, authority.RootIdentity{}, false, nil, "", processdomain.RefusalWorkspaceRootIdentity)
		if approved == nil {
			return nil, refusalAt(nil, processdomain.RefusalWorkspaceRootIdentity)
		}
		approvedPins[binding.ApprovedRoot] = approved
		relative, err := filepath.Rel(binding.ApprovedRoot, binding.ScopeRoot)
		if err != nil || add(binding.ScopeRoot, authority.RootIdentity{}, false, approved, relative, processdomain.RefusalCwdFence) == nil {
			return refuse()
		}
	}
	for _, binding := range launch.gitDirectories {
		parent := approvedPins[binding.ApprovedRoot]
		relative, err := filepath.Rel(binding.ApprovedRoot, binding.Path)
		if parent == nil || !insidePolicy(binding.ApprovedRoot, binding.Path) || err != nil ||
			binding.Identity.Device == "" || binding.Identity.Inode == "" ||
			add(binding.Path, binding.Identity, false, parent, relative, processdomain.RefusalDirectoryPolicy) == nil {
			return refuse()
		}
	}
	// Later measurements cannot hide an earlier path or image replacement.
	if err := measurement.Recheck(ctx); err != nil {
		return nil, err
	}
	retained = true
	return measurement, nil
}

// LiveRootIdentity measures an approved workspace root by path for one Shell
// preparation (path-bound approval, owner decision 2026-11-22). The path must
// name a real directory, not a link, owned by this user. The result is the
// operation's physical witness: the launch, the watchdog release and later
// result readback all compare against it, so a replacement after this point
// refuses and an old result stays tied to its original directory.
func LiveRootIdentity(path string) (authority.RootIdentity, error) {
	if !absolutePolicyPath(path) {
		return authority.RootIdentity{}, refusalAt(nil, processdomain.RefusalWorkspaceRootIdentity)
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return authority.RootIdentity{}, refusalAt(nil, processdomain.RefusalWorkspaceRootIdentity)
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s.Uid != uint32(os.Getuid()) || s.Ino == 0 {
		return authority.RootIdentity{}, refusalAt(nil, processdomain.RefusalWorkspaceRootIdentity)
	}
	return authority.RootIdentity{Device: strconv.FormatUint(uint64(s.Dev), 10), Inode: strconv.FormatUint(uint64(s.Ino), 10)}, nil
}
