package settings

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The transforms of the Codex host and the Task route. Its live and Agent checks
// are only read: nothing makes one any more. Each takes values a caller measured, and the times it read.

// Host is what one check of the selected Codex executable found. A nil
// TaskSource reports no source evidence.
type Host struct {
	ExecutablePath   string
	ExecutableSHA256 string
	Version          string
	Protocol         string
	SchemaSHA256     string
	BuildID          string
	TaskSource       *document.Object
	// SelectedPath is the path that was checked, which may lead to
	// ExecutablePath, and MissingPath the saved one where no file was found at
	// it. Empty is not measured, and allows nothing.
	SelectedPath string
	MissingPath  string
}

// Replaces refuses HostIncompatible for a host that may not take the place of the
// one d has. One without a proven handoff takes no place of a proven one: only the
// saved file itself may be found to prove less, or another file taken where the
// saved one is gone.
func (h Host) Replaces(d *document.Object) error {
	saved := d.At("nativeHosts.codex")
	if h.TaskSource.Text("handoff.status") == "supported" || saved.At("localVerification") == nil ||
		saved.Text("taskSource.evidence.handoff.status") != "supported" {
		return nil
	}
	if path := saved.Text("executablePath"); path == h.ExecutablePath || path == h.SelectedPath || path == h.MissingPath {
		return nil
	}
	return domain.ErrHostIncompatible
}

// Stepped writes the common members of one setup step.
func Stepped(d *document.Object, id string, members ...document.Pair) *document.Object {
	for _, member := range members {
		d = d.With("setup."+id+"."+member.Key, member.Value)
	}
	return d
}

// optional is a saved null for an empty text.
func optional(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// Bumped is d with its revision moved on.
func Bumped(d *document.Object) *document.Object {
	return d.With("revision", d.Count("revision")+1)
}

// relying reports a Task route of the current host generation, which alone can
// be used. A route of an earlier one is set aside: the owner's choice is kept
// and nothing is granted by it until a proven host of the same file takes it
// back.
func relying(d *document.Object) bool {
	route := d.At("nativeHosts.taskRoute")
	if route == nil {
		return false
	}
	// A route that names no generation is taken to be in use.
	at := route.Count("hostGeneration")
	return at == 0 || at >= d.Count("nativeHosts.generation")
}

// Verification is the record of what proved one setup step.
func Verification(profile string, revision uint64, workspaceID any, runtime, build, protocol, at string) *document.Object {
	return document.New(document.PairOf("profile", profile), document.PairOf("configRevision", float64(revision)), document.PairOf("workspaceId", workspaceID),
		document.PairOf("runtimeGeneration", runtime), document.PairOf("buildId", build), document.PairOf("protocol", protocol), document.PairOf("verifiedAt", at))
}

// RecordHost saves a checked host. A host or evidence that differs moves the
// host generation and drops what the previous one proved. The Task route is the
// owner's choice for one file: a version of it whose Task source is not proven
// sets the route aside, and the next proven one takes it back, within the time
// the owner approved. A proven host that replaces a proven one in use drops it,
// and so does a check of another file. It refuses HostIncompatible for a host that
// may not take the place of the saved one.
func RecordHost(host Host, now string) Change {
	return func(d *document.Object) (*document.Object, error) {
		if err := host.Replaces(d); err != nil {
			return nil, err
		}
		previous := d.At("nativeHosts.codex")
		contract := previous != nil && previous.Text("executablePath") == host.ExecutablePath &&
			previous.Text("executableSha256") == host.ExecutableSHA256 && previous.Text("version") == host.Version &&
			previous.Text("protocol") == host.Protocol && previous.Text("schemaSha256") == host.SchemaSHA256
		var evidence any
		if host.TaskSource != nil {
			evidence = host.TaskSource
		}
		sameSource := document.Same(previous.Get("taskSource.evidence"), evidence) &&
			(previous.At("taskSource") == nil || previous.Text("taskSource.localVerification.buildId") == host.BuildID)
		supported := host.TaskSource.Text("handoff.status") == "supported"
		route, current := d.At("nativeHosts.taskRoute"), relying(d)
		generation := d.Count("nativeHosts.generation")
		if !contract || !sameSource || current && !supported {
			generation++
		}
		local := document.New(document.PairOf("executableSha256", host.ExecutableSHA256), document.PairOf("schemaSha256", host.SchemaSHA256),
			document.PairOf("buildId", host.BuildID), document.PairOf("verifiedAt", now))
		var source, live, agentCheck, kept any
		if host.TaskSource != nil {
			source = document.New(document.PairOf("hostGeneration", float64(generation)), document.PairOf("localVerification", local), document.PairOf("evidence", host.TaskSource))
		}
		var liveCheck *document.Object
		if contract && previous.Text("liveVerification.buildId") == host.BuildID {
			liveCheck = previous.At("liveVerification")
			live = liveCheck
		}
		if contract && previous.Text("agentVerification.buildId") == host.BuildID {
			agentCheck = previous.At("agentVerification")
		}
		switch {
		case route == nil || previous.Text("executablePath") != host.ExecutablePath:
		case !supported:
			kept = route
		case !current:
			kept = route.With("hostGeneration", float64(generation))
		case contract && sameSource:
			kept = route
		}
		next := Bumped(d).With("nativeHosts", document.New(
			document.PairOf("generation", float64(generation)),
			document.PairOf("codex", document.New(
				document.PairOf("executablePath", host.ExecutablePath), document.PairOf("executableSha256", host.ExecutableSHA256),
				document.PairOf("version", host.Version), document.PairOf("protocol", host.Protocol), document.PairOf("schemaSha256", host.SchemaSHA256),
				document.PairOf("verifiedAt", now), document.PairOf("localVerification", local), document.PairOf("taskSource", source),
				document.PairOf("liveVerification", live), document.PairOf("agentVerification", agentCheck))),
			document.PairOf("taskRoute", kept),
		))
		var verified, needs any = nil, "Run the live Codex host check."
		if liveCheck != nil {
			verified = Verification("codex.app-server.live/1", generation, nil, host.ExecutableSHA256,
				liveCheck.Text("buildId"), host.Protocol, liveCheck.Text("verifiedAt"))
			needs = nil
		}
		next = Stepped(next, "hosts", document.PairOf("visited", true), document.PairOf("skipped", false), document.PairOf("configured", true),
			document.PairOf("reachable", "reachable"), document.PairOf("verified", verified), document.PairOf("needsAction", needs),
			document.PairOf("unavailable", nil), document.PairOf("outcomeUnknown", false))
		if agentCheck == nil {
			agentNeeds := "Run the live Codex host check first."
			if liveCheck != nil {
				agentNeeds = "Run the native Agent lineage check."
			}
			next = waiting(next, agentNeeds, liveCheck != nil)
		}
		return next, nil
	}
}

// The longest version a sentence for the owner carries.
const versionWords = 80

// HostFailed records a selected executable that is unreachable or unsupported.
// The host generation moves, which sets the Task route aside: a failed check
// removes nothing the owner chose.
func HostFailed(failure, version string) Change {
	return func(d *document.Object) (*document.Object, error) {
		selected := d.At("nativeHosts.codex") != nil
		next := Bumped(d)
		if selected {
			next = next.With("nativeHosts.generation", d.Count("nativeHosts.generation")+1).
				With("nativeHosts.codex.localVerification", nil).
				With("nativeHosts.codex.liveVerification", nil).
				With("nativeHosts.codex.agentVerification", nil)
		}
		reachable, needs, unavailable := "reachable", "", ""
		if failure == "unreachable" {
			reachable, needs = "unreachable", "Choose the Codex executable again or restore it, then recheck."
		}
		if failure == "unsupported" {
			unavailable = "This Codex version is not supported yet."
			if version != "" && len(version) <= versionWords {
				unavailable = "This Codex version (" + version + ") is not supported yet."
			}
		}
		next = Stepped(next, "hosts", document.PairOf("visited", true), document.PairOf("skipped", false), document.PairOf("configured", selected),
			document.PairOf("reachable", reachable), document.PairOf("verified", nil), document.PairOf("needsAction", optional(needs)),
			document.PairOf("unavailable", optional(unavailable)), document.PairOf("outcomeUnknown", false))
		return waiting(next, "Run the live Codex host check first.", false), nil
	}
}

// OfSavedHost makes failed, the record of a check, only where the saved file was
// checked. A file picked in its place and refused says nothing about it. selected
// is the path that was checked, empty for a check of the saved one, and canonical
// the file it leads to, empty where that is not known.
func OfSavedHost(selected, canonical string, failed Change) Change {
	return func(d *document.Object) (*document.Object, error) {
		saved := d.Text("nativeHosts.codex.executablePath")
		if saved != "" && selected != "" && saved != selected && saved != canonical {
			return d, nil
		}
		return failed(d)
	}
}

// ClearHost forgets the selected host.
func ClearHost(d *document.Object) (*document.Object, error) {
	if d.At("nativeHosts.codex") == nil {
		return d, nil
	}
	next := Bumped(d).With("nativeHosts.generation", d.Count("nativeHosts.generation")+1).
		With("nativeHosts.codex", nil).With("nativeHosts.taskRoute", nil)
	next = Stepped(next, "hosts", document.PairOf("visited", true), document.PairOf("skipped", false), document.PairOf("configured", false),
		document.PairOf("reachable", "unknown"), document.PairOf("verified", nil), document.PairOf("needsAction", "Choose a Codex executable to verify."),
		document.PairOf("unavailable", nil), document.PairOf("outcomeUnknown", false))
	return waiting(next, "Choose and verify a Codex host first.", false), nil
}

// TaskSourceMoved reports a host change that alters the Task evidence or route,
// with the host generation that withdraws the previous one. It stays withdrawn
// until a host check is saved and read back.
func TaskSourceMoved(before, after *document.Object) (uint64, bool) {
	previous, next := before.At("nativeHosts.codex.taskSource"), after.At("nativeHosts.codex.taskSource")
	route := before.At("nativeHosts.taskRoute")
	if previous == nil && next == nil && route == nil {
		return 0, false
	}
	if before.Count("nativeHosts.generation") == after.Count("nativeHosts.generation") &&
		document.Same(previous.Get("evidence"), next.Get("evidence")) &&
		previous.Text("localVerification.buildId") == next.Text("localVerification.buildId") &&
		document.Same(before.Get("nativeHosts.taskRoute"), after.Get("nativeHosts.taskRoute")) {
		return 0, false
	}
	return max(before.Count("nativeHosts.generation")+1, after.Count("nativeHosts.generation")), true
}

const instant = "2006-01-02T15:04:05.000Z"

// ClearRoute forgets the Task route.
func ClearRoute(d *document.Object) (*document.Object, error) {
	if d.At("nativeHosts.taskRoute") == nil {
		return d, nil
	}
	return Bumped(d).With("nativeHosts.taskRoute", nil), nil
}

// Moment is a time as the settings file spells it.
func Moment(at time.Time) string {
	return at.UTC().Format(instant)
}
