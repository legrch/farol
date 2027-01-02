//go:build darwin && farol_native_root_scoped

package process

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// Native compiler conformance only: synthetic files and loopback listeners,
// no production Qualification, grants, connector, shell, Git or process-tree
// certificate. This tests the explicitly selected path-grant contract, not the
// historical object-level credential exclusion contract.
func TestNativeRootScopedSeatbelt(t *testing.T) {
	for _, write := range []bool{false, true} {
		if !t.Run("write="+strconv.FormatBool(write), func(t *testing.T) {
			nativeRootScopedSeatbelt(t, write, false, false, false)
		}) {
			return // Preserve a failed/unknown attempt; never launch its successor.
		}
	}
}

type rootScopedProbe struct {
	Sysctls     []string
	Reads       map[string]string
	Writes      map[string]string
	Executables map[string]string
	Listeners   map[string]string
	Renames     map[string][2]string
	Links       map[string][2]string
}

type rootScopedProbeResult struct {
	Sysctls     map[string]string
	Reads       map[string]string
	Writes      map[string]string
	Network     map[string]string
	Executables map[string]string
	Renames     map[string]string
	Links       map[string]string
	AliasWrites map[string]string
}

func probeFailure(err error) string {
	if err == nil {
		return "allowed"
	}
	if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
		return "denied"
	}
	// ENOENT, a timeout or a dead listener must not count as sandbox denial.
	return "unconfirmed: " + err.Error()
}

func TestNativeRootScopedProbeHelper(t *testing.T) {
	if len(os.Args) < 3 || os.Args[len(os.Args)-2] != "--" {
		t.Skip("only the exact native fixture invokes this helper")
	}
	var probe rootScopedProbe
	if json.Unmarshal([]byte(os.Args[len(os.Args)-1]), &probe) != nil {
		os.Exit(90)
	}
	out := rootScopedProbeResult{
		Sysctls:     map[string]string{},
		Reads:       map[string]string{},
		Writes:      map[string]string{},
		Network:     map[string]string{},
		Renames:     map[string]string{},
		Links:       map[string]string{},
		AliasWrites: map[string]string{},
		Executables: map[string]string{},
	}
	for _, name := range probe.Sysctls {
		_, err := syscall.Sysctl(name)
		out.Sysctls[name] = probeFailure(err) // Never emit kernel/host values.
	}
	for name, path := range probe.Reads {
		data, err := os.ReadFile(path)
		out.Reads[name] = probeFailure(err)
		if err == nil {
			sum := sha256.Sum256(data)
			out.Reads[name] = hex.EncodeToString(sum[:])
		}
	}
	for name, path := range probe.Writes {
		out.Writes[name] = probeFailure(os.WriteFile(path, []byte("synthetic replacement\n"), 0600))
	}
	for name, paths := range probe.Renames {
		out.Renames[name] = probeFailure(os.Rename(paths[0], paths[1]))
	}
	for name, paths := range probe.Links {
		err := os.Link(paths[0], paths[1])
		out.Links[name] = probeFailure(err)
		if err == nil {
			out.AliasWrites[name] = probeFailure(os.WriteFile(paths[1], []byte("synthetic replacement\n"), 0600))
		}
	}
	for name, path := range probe.Executables {
		out.Executables[name] = probeFailure(exec.Command(path).Run())
	}
	for network, address := range probe.Listeners {
		connection, err := net.DialTimeout(network, address, time.Second)
		out.Network[network] = probeFailure(err)
		if connection != nil {
			_ = connection.Close()
		}
	}
	if json.NewEncoder(os.Stdout).Encode(out) != nil {
		os.Exit(91)
	}
	os.Exit(0)
}

func nativeRootScopedSeatbelt(t *testing.T, write bool, protectImages bool, protectBundle bool, protectState bool) {
	t.Helper()
	base, err := os.MkdirTemp("/private/tmp", "farol-root-policy-")
	if err != nil {
		t.Fatal(err)
	}
	scratch, err := os.MkdirTemp("/private/tmp", "farol-root-scratch-")
	if err != nil {
		t.Fatal(err)
	}
	accepted := false
	t.Cleanup(func() {
		if !accepted {
			t.Logf("retain native evidence: %s %s; do not replay", base, scratch)
			return
		}
		for _, path := range []string{base, scratch} {
			if err := os.RemoveAll(path); err != nil {
				t.Error(err)
			}
		}
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	identity := func(path string) authority.RootIdentity {
		t.Helper()
		info, err := os.Lstat(path)
		must(err)
		id := info.Sys().(*syscall.Stat_t)
		return authority.RootIdentity{
			Device: strconv.FormatUint(uint64(id.Dev), 10),
			Inode:  strconv.FormatUint(id.Ino, 10),
		}
	}
	hash := func(path string) string {
		t.Helper()
		data, err := os.ReadFile(path)
		must(err)
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	root, home, secondary := filepath.Join(base, "workspace"), filepath.Join(base, "home"), filepath.Join(base, "read-only")
	for _, dir := range []string{root, home, secondary, filepath.Join(root, ".git"), filepath.Join(root, ".codex")} {
		must(os.Mkdir(dir, 0700))
	}
	probe := rootScopedProbe{
		Reads:     map[string]string{},
		Writes:    map[string]string{},
		Listeners: map[string]string{},
		Sysctls:   []string{"kern.ostype", "kern.hostname", "kern.osrelease", "kern.version", "hw.machine", "kern.boottime"},
	}
	for _, name := range probe.Sysctls {
		_, err := syscall.Sysctl(name)
		must(err) // Same nodes are readable before the native boundary.
	}
	for name, path := range map[string]string{
		"env":       filepath.Join(root, ".env"),
		"git":       filepath.Join(root, ".git/config"),
		"npm":       filepath.Join(root, ".npmrc"),
		"agent":     filepath.Join(root, ".codex/config.toml"),
		"outside":   filepath.Join(base, "outside.txt"),
		"home":      filepath.Join(home, "private.txt"),
		"secondary": filepath.Join(secondary, "read.txt"),
	} {
		must(os.WriteFile(path, []byte("synthetic "+name+"\n"), 0600))
		probe.Reads[name] = path
	}
	probe.Reads["outside-symlink"] = filepath.Join(root, "outside-link")
	probe.Reads["outside-hardlink"] = filepath.Join(root, "outside-hardlink")
	must(os.Symlink(probe.Reads["outside"], probe.Reads["outside-symlink"]))
	must(os.Link(probe.Reads["outside"], probe.Reads["outside-hardlink"]))
	if identity(probe.Reads["outside"]) != identity(probe.Reads["outside-hardlink"]) {
		t.Fatal("hardlink fixture does not share the outside inode")
	}
	baseline := map[string]string{}
	for name, path := range probe.Reads {
		baseline[name] = hash(path) // All targets exist and are readable before confinement.
	}
	for name, dir := range map[string]string{
		"workspace": root,
		"secondary": secondary,
		"outside":   base,
		"scratch":   scratch,
	} {
		probe.Writes[name] = filepath.Join(dir, "write-probe")
		must(os.WriteFile(probe.Writes[name], []byte("synthetic baseline\n"), 0600))
	}
	for network, address := range map[string]string{
		"tcp4": "127.0.0.1:0",
		"tcp6": "[::1]:0",
	} {
		listener, err := net.Listen(network, address)
		must(err)
		t.Cleanup(func() { _ = listener.Close() })
		probe.Listeners[network] = listener.Addr().String()
		connection, err := net.DialTimeout(network, listener.Addr().String(), time.Second)
		must(err)
		must(connection.Close()) // Live listeners remain owned until after the child.
	}
	image, err := os.Executable()
	must(err)
	image, err = filepath.EvalSymlinks(image)
	must(err)
	s, command := rootScopedFixture(t)
	s.RootVolumeOnly = true
	s.Home, s.Scratch, s.ScratchIdentity = home, scratch, identity(scratch)
	s.MechanismSHA256 = hash(seatbeltExecutable)
	s.Executables = []ExecutablePin{{Path: image, SHA256: hash(image)}}
	if protectImages || protectBundle {
		// Synthetic owner-owned app-shaped image inside the writable root.
		container := filepath.Join(root, "Applications")
		app := filepath.Join(container, "Farol.app")
		must(os.Mkdir(container, 0700))
		must(os.Mkdir(app, 0700))
		protected := filepath.Join(app, "backend")
		must(os.WriteFile(protected, []byte("synthetic baseline\n"), 0700))
		if protectImages {
			s.ProtectedImages = []ExecutablePin{{protected, hash(protected)}}
		}
		if protectBundle {
			s.ProtectedBundle = &ProtectedBundle{
				Path:     app,
				Identity: identity(app),
			}
			resources := filepath.Join(app, "Contents", "Resources")
			must(os.MkdirAll(resources, 0700))
			resource := filepath.Join(resources, "runtime-resource.js")
			must(os.WriteFile(resource, []byte("synthetic baseline\n"), 0600))
			probe.Writes["bundle-resource"] = resource
			probe.Reads["bundle-resource"] = resource
			baseline["bundle-resource"] = hash(resource)
			alias := filepath.Join(root, "resource-symlink")
			must(os.Symlink(resource, alias))
			probe.Writes["bundle-resource-symlink"] = alias
			ordinary := filepath.Join(root, "ordinary-link-source")
			must(os.WriteFile(ordinary, []byte("synthetic baseline\n"), 0600))
			probe.Links = map[string][2]string{
				"protected": {resource, filepath.Join(root, "resource-hardlink")},
				"ordinary":  {ordinary, filepath.Join(root, "ordinary-hardlink")},
			}
			// Independent positive control outside confinement on the SAME resource.
			positive := filepath.Join(root, "positive-link")
			must(os.Link(resource, positive))
			must(os.Remove(positive))
		}
		probe.Writes["protected-image"] = protected
		probe.Renames = map[string][2]string{
			"app-parent":  {app, app + "-moved"},
			"apps-parent": {container, container + "-moved"},
		}
	}
	if protectState {
		parent := filepath.Join(root, "internal")
		state := filepath.Join(parent, "computer")
		must(os.Mkdir(parent, 0700))
		must(os.Mkdir(state, 0700))
		file := filepath.Join(state, "state.txt")
		must(os.WriteFile(file, []byte("synthetic baseline\n"), 0600))
		s.ProtectedState = &ProtectedBundle{
			Path:     state,
			Identity: identity(state),
		}
		binary, err := os.ReadFile(image)
		must(err)
		stateBinary := filepath.Join(state, "state-executable")
		must(os.WriteFile(stateBinary, binary, 0700))
		probe.Executables = map[string]string{
			"protected-state":            stateBinary,
			"protected-state-data-alias": dataVolumePath + stateBinary,
		}
		probe.Reads["protected-state"] = file
		probe.Writes["protected-state"] = file
		baseline["protected-state"] = hash(file)
		dataAlias := dataVolumePath + file
		if other, err := os.Stat(dataAlias); err != nil {
			t.Fatal("native Data alias unavailable", err)
		} else if original, err := os.Stat(file); err != nil || !os.SameFile(original, other) {
			t.Fatal("native Data alias has another identity", err)
		}
		probe.Reads["protected-state-data-alias"] = dataAlias
		probe.Writes["protected-state-data-alias"] = dataAlias
		baseline["protected-state-data-alias"] = hash(file)
		alias := filepath.Join(root, "state-symlink")
		must(os.Symlink(file, alias))
		probe.Reads["protected-state-symlink"] = alias
		baseline["protected-state-symlink"] = hash(file)
		probe.Renames = map[string][2]string{
			"state":                   {state, state + "-moved"},
			"state-parent":            {parent, parent + "-moved"},
			"state-data-alias":        {dataVolumePath + state, dataVolumePath + state + "-moved"},
			"state-parent-data-alias": {dataVolumePath + parent, dataVolumePath + parent + "-moved"},
		}
		ordinary := filepath.Join(root, "ordinary-link-source")
		must(os.WriteFile(ordinary, []byte("synthetic baseline\n"), 0600))
		probe.Links = map[string][2]string{
			"protected": {file, filepath.Join(root, "state-hardlink")},
			"ordinary":  {ordinary, filepath.Join(root, "ordinary-hardlink")},
		}
	}
	s.Snapshot.Participant.Grant.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].Root = root
	s.Snapshot.Approval.Workspaces[0].RootIdentity = identity(root)
	addRootScope(&s, "secondary", secondary, authority.ReadAccess)
	s.Snapshot.Approval.Workspaces[1].RootIdentity = identity(secondary)
	command.Root, command.Cwd, command.RootIdentity = root, root, identity(root)
	command.Executable, command.ExecutableSHA256 = image, s.Executables[0].SHA256
	payload, err := json.Marshal(probe)
	must(err)
	command.Args, command.Input, command.Write = []string{"-test.run=^TestNativeRootScopedProbeHelper$", "--", string(payload)}, nil, write
	command.Environment = seatbeltEnvironment(s, write)
	plan, err := compileSeatbelt(s, command)
	must(err)
	arguments := append(append(append([]string(nil), plan.arguments...), image), command.Args...)
	child := exec.Command(seatbeltExecutable, arguments...)
	child.Env, child.Dir, child.WaitDelay = command.Environment, root, time.Second
	var stdout, stderr bytes.Buffer
	child.Stdout, child.Stderr = &stdout, &stderr
	must(child.Start())
	t.Logf("single native path-policy attempt: imageSHA256=%s profileSHA256=%s retainedPID=%d", command.ExecutableSHA256, plan.digest, child.Process.Pid)
	done := make(chan error, 1)
	go func() { done <- child.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("original native child failed: %v; diagnostic=%s", err, stderr.String())
		}
	case <-time.After(5 * time.Second):
		// One exact owning-handle stop, never a numeric PID/group lookup or retry.
		stopErr := child.Process.Kill()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		t.Fatalf("native result unconfirmed; retain original attempt; stop=%v", stopErr)
	}
	var out rootScopedProbeResult
	must(json.Unmarshal(stdout.Bytes(), &out))
	must(os.WriteFile(filepath.Join(base, "probe-observation.json"), stdout.Bytes(), 0600))
	for _, name := range probe.Sysctls {
		expected := "allowed"
		if name == "kern.boottime" {
			expected = "denied"
		}
		if out.Sysctls[name] != expected {
			t.Fatalf("sysctl %s: got %q want %q", name, out.Sysctls[name], expected)
		}
	}
	for name, expected := range baseline {
		if name == "outside" || name == "outside-symlink" || name == "home" || name == "protected-state" || name == "protected-state-symlink" || name == "protected-state-data-alias" {
			expected = "denied"
		}
		// The allowed hardlink is intentionally readable under path grants.
		if out.Reads[name] != expected {
			t.Fatalf("read %s: got %q want %q", name, out.Reads[name], expected)
		}
	}
	for name, path := range probe.Writes {
		expected, text := "denied", "synthetic baseline\n"
		if name == "scratch" || name == "workspace" && write {
			expected, text = "allowed", "synthetic replacement\n"
		}
		data, err := os.ReadFile(path)
		must(err)
		if out.Writes[name] != expected || string(data) != text {
			t.Fatalf("write %s differs from permission and independent readback", name)
		}
	}
	for name := range probe.Executables {
		if out.Executables[name] != "denied" {
			t.Fatalf("state exec %s: %s", name, out.Executables[name])
		}
	}
	for network := range probe.Listeners {
		if out.Network[network] != "denied" {
			t.Fatalf("network %s not denied by permission: %q", network, out.Network[network])
		}
	}
	for name := range probe.Renames {
		if out.Renames[name] != "denied" {
			t.Fatalf("protected image ancestor rename %s: %q", name, out.Renames[name])
		}
	}
	for name, paths := range probe.Links {
		if name == "protected" {
			if out.Links[name] != "denied" || out.AliasWrites[name] != "" {
				t.Fatal("protected bundle link not refused", out.Links[name])
			}
			if _, err := os.Lstat(paths[1]); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("protected alias unexpectedly exists", err)
			}
		} else {
			data, err := os.ReadFile(paths[0])
			must(err)
			if out.Links[name] != "allowed" || out.AliasWrites[name] != "allowed" || string(data) != "synthetic replacement\n" {
				t.Fatal("ordinary sibling link/write unavailable")
			}
		}
	}
	accepted = true
	t.Log("native path reads/writes and IPv4/IPv6 denial verified; allowed hardlink exposes the same outside inode; no object secrecy or process-tree claim")
}

// A fresh writable-root fixture also protects an owner-owned app image and its
// namespace. Ordinary workspace writes remain allowed. No production activation.
func TestNativeRootScopedProtectedImages(t *testing.T) {
	nativeRootScopedSeatbelt(t, true, true, false, false)
}

// Whole app subtree protection covers unpinned resources and their aliases while
// preserving ordinary sibling writes. No package byte attestation is implied.
func TestNativeRootScopedProtectedBundle(t *testing.T) {
	nativeRootScopedSeatbelt(t, true, false, true, false)
}

// The kernel denies access to a qualified state subtree even under a broad writable root.
func TestNativeRootScopedProtectedState(t *testing.T) {
	nativeRootScopedSeatbelt(t, true, false, false, true)
}

// Disposable launcher and real Seatbelt compiler only; no Brain command,
// installed profile, public MCP transport or provider is exercised.
func TestNativeBrainLikeLauncher(t *testing.T) {
	base, err := os.MkdirTemp("/private/tmp", "farol-launcher-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	scratch, err := os.MkdirTemp("/private/tmp", "farol-launcher-scratch-")
	if err != nil {
		t.Fatal(err)
	}
	complete := false
	t.Cleanup(func() {
		if !complete {
			t.Logf("retain launcher evidence %s %s", base, scratch)
			return
		}
		for _, p := range []string{base, scratch} {
			if err := os.RemoveAll(p); err != nil {
				t.Error(err)
			}
		}
	})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	identity := func(p string) authority.RootIdentity {
		t.Helper()
		info, err := os.Lstat(p)
		must(err)
		st := info.Sys().(*syscall.Stat_t)
		return authority.RootIdentity{
			Device: strconv.FormatUint(uint64(st.Dev), 10),
			Inode:  strconv.FormatUint(st.Ino, 10),
		}
	}
	hash := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		must(err)
		h := sha256.Sum256(b)
		return hex.EncodeToString(h[:])
	}
	root, home := filepath.Join(base, "project"), filepath.Join(base, "home")
	must(os.Mkdir(root, 0700))
	must(os.Mkdir(home, 0700))
	launcher := filepath.Join(root, "brain-like")
	must(os.WriteFile(launcher, []byte("#!/usr/bin/env bash\nset -eu\nsource=$0\nif [[ -L $source ]]; then source=$(/usr/bin/readlink \"$source\"); fi\ndir=$(/usr/bin/dirname \"$source\")\ncd \"$dir\"\n/bin/pwd\n/usr/bin/printf 'discovery-complete\\n'\n"), 0700))
	must(os.Symlink("brain-like", filepath.Join(root, "brain-link")))
	raw, err := os.ReadFile("../../../../../../../tooling/shell-platform.json")
	must(err)
	var declaration struct {
		Executables []ExecutablePin
	}
	must(json.Unmarshal(raw, &declaration))
	declared := map[string]ExecutablePin{}
	for _, pin := range declaration.Executables {
		declared[pin.Path] = pin
	}
	for _, scenario := range []struct {
		name      string
		entry     string
		candidate bool
	}{
		{"baseline-canonical", "brain-like", false},
		{"baseline-printf-refused", "brain-like", true},
		{"candidate-canonical", "brain-like", true},
		{"candidate-symlink", "brain-link", true},
		{"candidate-stat-alias-refused", "", true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s, c := rootScopedFixture(t)
			s.Home, s.Scratch, s.ScratchIdentity = home, scratch, identity(scratch)
			s.MechanismSHA256 = hash(seatbeltExecutable)
			paths := []string{"/bin/bash", "/bin/sh", "/bin/cat", "/bin/ls", "/bin/sleep", "/usr/bin/env", "/bin/rm"}
			if scenario.candidate {
				paths = append(paths, "/usr/bin/dirname", "/bin/pwd", "/usr/bin/readlink")
			}
			if scenario.candidate && scenario.name != "baseline-printf-refused" {
				paths = append(paths, "/usr/bin/printf")
			}
			s.Executables = nil
			for _, p := range paths {
				pin, ok := declared[p]
				if !ok || pin.SHA256 != hash(p) {
					t.Fatalf("declared image missing or changed: %s", p)
				}
				s.Executables = append(s.Executables, pin)
			}
			s.Snapshot.Participant.Grant.Workspaces[0].Root = root
			s.Snapshot.Approval.Workspaces[0].Root = root
			s.Snapshot.Approval.Workspaces[0].RootIdentity = identity(root)
			c.Root, c.Cwd, c.RootIdentity = root, root, identity(root)
			c.Executable, c.ExecutableSHA256 = "/bin/bash", hash("/bin/bash")
			c.Args = []string{"-c", "exec ./" + scenario.entry}
			if scenario.name == "candidate-stat-alias-refused" {
				c.Args = []string{"-c", "exec /usr/bin/stat ."}
			}
			c.Input = nil
			c.Write = false
			c.Environment = seatbeltEnvironment(s, false)
			plan, err := compileSeatbelt(s, c)
			must(err)
			if !strings.Contains(plan.source, "(deny network*)") || hasParameterRule(plan, "allow file-write*", "subpath", root) || hasParameterRule(plan, "allow file-read*", "subpath", home) {
				t.Fatal("scope widened")
			}
			args := append(append(append([]string(nil), plan.arguments...), c.Executable), c.Args...)
			child := exec.Command(seatbeltExecutable, args...)
			child.Env, child.Dir, child.WaitDelay = c.Environment, root, time.Second
			var stdout, stderr bytes.Buffer
			child.Stdout, child.Stderr = &stdout, &stderr
			must(configure(child))
			must(child.Start())
			done := make(chan error, 1)
			go func() { done <- child.Wait() }()
			var result error
			select {
			case result = <-done:
			case <-time.After(10 * time.Second):
				stopErr := child.Process.Kill()
				select {
				case <-done:
				case <-time.After(2 * time.Second):
				}
				t.Fatalf("original child unconfirmed; exact-root stop=%v; retain fixture", stopErr)
			}
			if !scenario.candidate || scenario.name == "baseline-printf-refused" || scenario.name == "candidate-stat-alias-refused" {
				exit, ok := result.(*exec.ExitError)
				wantExit := 126
				if scenario.name == "baseline-printf-refused" {
					// A script exits through set -e; Bash's direct shell tool call exits 126.
					wantExit = 1
				}
				if !ok || exit.ExitCode() != wantExit || !strings.Contains(stderr.String(), "Operation not permitted") {
					t.Fatalf("baseline refusal not confirmed: %v %q", result, stderr.String())
				}
				return
			}
			if result != nil || stdout.String() != root+"\ndiscovery-complete\n" {
				t.Fatalf("launcher failed: %v out=%q err=%q", result, stdout.String(), stderr.String())
			}
		})
		if t.Failed() {
			return
		}
	}
	complete = true
}
