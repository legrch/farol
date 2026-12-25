package settings

import (
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// The transforms of the Codex host, its live and Agent checks and the Task
// route. Each takes values a caller measured, and the times it read.

// Host is what one check of the selected Codex executable found. A nil
// TaskSource reports no source evidence.
type Host struct {
	ExecutablePath, ExecutableSHA256 string
	Version, Protocol, SchemaSHA256  string
	BuildID                          string
	TaskSource                       *document.Object
	// SelectedPath is the path that was checked, which may lead to
	// ExecutablePath, and MissingPath the saved one where no file was found at
	// it. Empty is not measured, and allows nothing.
	SelectedPath, MissingPath string
}

// Matches reports source evidence that describes this host and no other.
func (h Host) Matches() bool {
	if h.TaskSource == nil {
		return true
	}
	for _, side := range []string{"handoff", "followup"} {
		witness := h.TaskSource.At(side)
		if witness.Text("executablePath") != h.ExecutablePath || witness.Text("executableSha256") != h.ExecutableSHA256 ||
			witness.Text("baseSchemaSha256") != h.SchemaSHA256 {
			return false
		}
	}
	return h.TaskSource.Text("handoff.status") != "supported" || h.TaskSource.Text("handoff.contract.version") == h.Version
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
	return HostIncompatible
}

// step writes the common members of one setup step.
func step(d *document.Object, id string, members ...document.Pair) *document.Object {
	for _, member := range members {
		d = d.With("setup."+id+"."+member.Key, member.Value)
	}
	return d
}

func kv(key string, value any) document.Pair { return document.Pair{Key: key, Value: value} }

// optional is a saved null for an empty text.
func optional(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func bumped(d *document.Object) *document.Object { return d.With("revision", d.Count("revision")+1) }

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

func verification(profile string, revision uint64, workspaceID any, runtime, build, protocol, at string) *document.Object {
	return document.New(kv("profile", profile), kv("configRevision", float64(revision)), kv("workspaceId", workspaceID),
		kv("runtimeGeneration", runtime), kv("buildId", build), kv("protocol", protocol), kv("verifiedAt", at))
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
		local := document.New(kv("executableSha256", host.ExecutableSHA256), kv("schemaSha256", host.SchemaSHA256),
			kv("buildId", host.BuildID), kv("verifiedAt", now))
		var source, live, agentCheck, kept any
		if host.TaskSource != nil {
			source = document.New(kv("hostGeneration", float64(generation)), kv("localVerification", local), kv("evidence", host.TaskSource))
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
		next := bumped(d).With("nativeHosts", document.New(
			kv("generation", float64(generation)),
			kv("codex", document.New(
				kv("executablePath", host.ExecutablePath), kv("executableSha256", host.ExecutableSHA256),
				kv("version", host.Version), kv("protocol", host.Protocol), kv("schemaSha256", host.SchemaSHA256),
				kv("verifiedAt", now), kv("localVerification", local), kv("taskSource", source),
				kv("liveVerification", live), kv("agentVerification", agentCheck))),
			kv("taskRoute", kept),
		))
		var verified, needs any = nil, "Run the live Codex host check."
		if liveCheck != nil {
			verified = verification("codex.app-server.live/1", generation, nil, host.ExecutableSHA256,
				liveCheck.Text("buildId"), host.Protocol, liveCheck.Text("verifiedAt"))
			needs = nil
		}
		next = step(next, "hosts", kv("visited", true), kv("skipped", false), kv("configured", true),
			kv("reachable", "reachable"), kv("verified", verified), kv("needsAction", needs),
			kv("unavailable", nil), kv("outcomeUnknown", false))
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

// Live is the answered live check of the selected host.
type Live struct{ Model, ExecutableSHA256, SchemaSHA256, BuildID string }

// Names reports that a live check is of the host now selected.
func (l Live) Names(d *document.Object) bool {
	host := d.At("nativeHosts.codex")
	return host != nil && host.Text("executableSha256") == l.ExecutableSHA256 && host.Text("schemaSha256") == l.SchemaSHA256
}

// RecordLive saves a live check of the selected host.
func RecordLive(live Live, now string) Change {
	return func(d *document.Object) (*document.Object, error) {
		host := d.At("nativeHosts.codex")
		if host == nil {
			return d, nil
		}
		next := bumped(d).With("nativeHosts.codex.liveVerification", document.New(
			kv("model", live.Model), kv("executableSha256", live.ExecutableSHA256), kv("schemaSha256", live.SchemaSHA256),
			kv("buildId", live.BuildID), kv("dynamicTool", "farol_ping"), kv("verifiedAt", now)))
		next = step(next, "hosts", kv("visited", true), kv("skipped", false), kv("configured", true),
			kv("reachable", "reachable"),
			kv("verified", verification("codex.app-server.live/1", d.Count("nativeHosts.generation"), nil,
				live.ExecutableSHA256, live.BuildID, host.Text("protocol"), now)),
			kv("needsAction", nil), kv("unavailable", nil), kv("outcomeUnknown", false))
		if host.At("agentVerification") == nil {
			next = waiting(next, "Run the native Agent lineage check.", true)
		}
		return next, nil
	}
}

// Lineage reports an Agent check that agrees with the selected host, its live
// check, the verified Computer folder and a settled Computer step.
func Lineage(d, check *document.Object) bool {
	host := d.At("nativeHosts.codex")
	live := host.At("liveVerification")
	workspace, _ := folderAt(d.List("computer.workspaces"), check.Text("workspaceId"))
	verified := d.At("setup.computer.verified")
	generation := check.Count("computerGeneration")
	return host != nil && live != nil &&
		host.Text("executableSha256") == check.Text("executableSha256") &&
		host.Text("schemaSha256") == check.Text("schemaSha256") &&
		live.Text("executableSha256") == check.Text("executableSha256") &&
		live.Text("schemaSha256") == check.Text("schemaSha256") &&
		live.Text("buildId") == check.Text("buildId") &&
		generation == d.Count("computer.generation") && workspace != nil &&
		verified != nil && verified.Text("workspaceId") == check.Text("workspaceId") &&
		verified.Count("configRevision") == generation && verified.Text("buildId") == check.Text("buildId") &&
		d.Text("setup.computer.reachable") == "reachable" && !d.Flag("setup.computer.outcomeUnknown")
}

// RecordAgent saves a completed Agent lineage check; check holds its fields as
// the file names them.
func RecordAgent(check *document.Object, now string) Change {
	return func(d *document.Object) (*document.Object, error) {
		if d.At("nativeHosts.codex") == nil {
			return d, nil
		}
		revision := d.Count("revision") + 1
		next := d.With("revision", revision).
			With("nativeHosts.codex.agentVerification", check.With("verifiedAt", now)).
			With("setup.verify", d.At("setup.verify").Without("recovery"))
		return step(next, "verify", kv("visited", true), kv("skipped", false), kv("configured", true),
			kv("reachable", "reachable"),
			kv("verified", verification("codex.native-agent.lineage/1", revision, check.Get("workspaceId"),
				check.Text("executableSha256"), check.Text("buildId"), check.Text("transport"), now)),
			kv("needsAction", nil), kv("unavailable", nil), kv("outcomeUnknown", false)), nil
	}
}

// AgentFailed records how an Agent check ended without a proof: failed,
// running, outcome_unknown or workspace_not_verified.
func AgentFailed(failure string) Change {
	return func(d *document.Object) (*document.Object, error) {
		host := d.At("nativeHosts.codex")
		if host == nil {
			return d, nil
		}
		unknown, running := failure == "outcome_unknown", failure == "running"
		reachable, needs := "unreachable", "Recheck the native Agent contract before running it again."
		if unknown || running || failure == "workspace_not_verified" {
			reachable = "unknown"
		}
		switch {
		case failure == "workspace_not_verified":
			needs = "Verify read access to one workspace first."
		case running:
			needs = "Rejoin the same native Agent assignment to collect its result."
		case unknown:
			needs = "Inspect and explicitly rejoin the same native Agent assignment before another launch."
		}
		next := bumped(d).With("nativeHosts.codex.agentVerification", nil).
			With("setup.verify", d.At("setup.verify").Without("recovery"))
		if running || unknown {
			next = next.With("setup.verify.recovery", "rejoin_agent")
		}
		return step(next, "verify", kv("visited", true), kv("skipped", false),
			kv("configured", host.At("liveVerification") != nil), kv("reachable", reachable), kv("verified", nil),
			kv("needsAction", needs), kv("unavailable", nil), kv("outcomeUnknown", unknown)), nil
	}
}

// LiveFailed records how a live check ended without a proof: failed,
// model_unavailable or outcome_unknown.
func LiveFailed(failure string) Change {
	return func(d *document.Object) (*document.Object, error) {
		if d.At("nativeHosts.codex") == nil {
			return d, nil
		}
		unknown := failure == "outcome_unknown"
		reachable, needs, unavailable := "unreachable", "", ""
		switch {
		case failure == "model_unavailable":
			reachable, unavailable = "reachable", "The selected host does not offer gpt-6-astra without provider fallback."
		case unknown:
			reachable, needs = "unknown", "Inspect the Codex host before deliberately running another live check."
		case failure == "failed":
			needs = "Recheck the selected Codex executable, then run the live check again."
		}
		next := bumped(d).With("nativeHosts.codex.liveVerification", nil).With("nativeHosts.codex.agentVerification", nil)
		next = step(next, "hosts", kv("visited", true), kv("skipped", false), kv("configured", true),
			kv("reachable", reachable), kv("verified", nil), kv("needsAction", optional(needs)),
			kv("unavailable", optional(unavailable)), kv("outcomeUnknown", unknown))
		agentNeeds := "Run the live Codex host check first."
		if unknown {
			agentNeeds = "Resolve the live Codex host outcome before checking Agent lineage."
		}
		return waiting(next, agentNeeds, false), nil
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
		next := bumped(d)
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
		next = step(next, "hosts", kv("visited", true), kv("skipped", false), kv("configured", selected),
			kv("reachable", reachable), kv("verified", nil), kv("needsAction", optional(needs)),
			kv("unavailable", optional(unavailable)), kv("outcomeUnknown", false))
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
	next := bumped(d).With("nativeHosts.generation", d.Count("nativeHosts.generation")+1).
		With("nativeHosts.codex", nil).With("nativeHosts.taskRoute", nil)
	next = step(next, "hosts", kv("visited", true), kv("skipped", false), kv("configured", false),
		kv("reachable", "unknown"), kv("verified", nil), kv("needsAction", "Choose a Codex executable to verify."),
		kv("unavailable", nil), kv("outcomeUnknown", false))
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

// A route is approved for half a day at most.
const routeLifetime = 12 * time.Hour

const instant = "2006-01-02T15:04:05.000Z"

// RecordRoute saves an owner-approved Task route of this exact revision, host,
// Computer verification and folder.
func RecordRoute(route *document.Object, revision uint64, now string) Change {
	return func(d *document.Object) (*document.Object, error) {
		at, err := time.ParseInLocation(instant, now, time.UTC)
		if err != nil || d.Count("revision") != revision {
			return nil, InputInvalid
		}
		id := route.Text("workspaceId")
		workspace, _ := folderAt(d.List("computer.workspaces"), id)
		verified := d.At("setup.computer.verified")
		expires, millis := int64(route.Count("expiresAt")), at.UnixMilli()
		if d.At("nativeHosts.codex.localVerification") == nil ||
			route.Count("hostGeneration") != d.Count("nativeHosts.generation") ||
			route.Count("computerGeneration") != d.Count("computer.generation") ||
			verified == nil || verified.Text("workspaceId") != id ||
			verified.Count("configRevision") != d.Count("computer.generation") ||
			workspace.At("rootIdentity") == nil ||
			workspace.At("gitMetadata") == nil || workspace.Text("gitMetadata.commonDirectory") != route.Text("gitCommonDirectory") ||
			route.Text("execution.sandbox") == "workspace-write" && workspace.Text("access") != "write" ||
			expires <= millis || expires > millis+routeLifetime.Milliseconds() {
			return nil, InputInvalid
		}
		return bumped(d).With("nativeHosts.taskRoute", route), nil
	}
}

// ClearRoute forgets the Task route.
func ClearRoute(d *document.Object) (*document.Object, error) {
	if d.At("nativeHosts.taskRoute") == nil {
		return d, nil
	}
	return bumped(d).With("nativeHosts.taskRoute", nil), nil
}
