// Package evidence builds the support report of this computer: a small,
// content-free summary the owner saves to a file of their choice. It is an
// allowlist. Only the members named here leave, so a new field of the log or of
// the settings does not appear by itself. The bytes are the ones the report has
// always had: schema 2, two-space JSON in this order, and a final newline.
package evidence

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

const (
	// reportBytes bounds the report without its operations: anything larger
	// means something that does not belong in it was added.
	reportBytes = 64 << 10
	// totalBytes bounds a report with its operations.
	totalBytes = 12 << 20
)

// CodeTooLarge refuses a report past its limit.
const CodeTooLarge = "SUPPORT_EXPORT_TOO_LARGE"

// Facts is what only the desktop knows of itself.
type Facts struct {
	GeneratedAt  string
	Build        Build
	Runtime      Runtime
	Capabilities Capabilities
	Embedded     Embedded
	Tasks        Tasks
	// OSVersion, EngineSHA256, Update, Tunnel and Ends are what a fault is
	// found by. Each is nil or empty where the desktop did not know it.
	OSVersion    *string
	EngineSHA256 *string
	Update       *Update
	Tunnel       *Tunnel
	Ends         []End
}

// Update is where the updater stands.
type Update struct {
	Phase     string
	Code      *string
	BlockedBy *string
	Version   *string
}

// Tunnel is the tunnel as the desktop last knew it.
type Tunnel struct {
	// Current is false where no engine answers: Running is then absent and
	// WasRunning is what was last known.
	Current    bool
	Running    *bool
	WasRunning *bool
	Unresolved bool
	Exited     *bool
	ExitCode   *int32
	Signal     *string
}

// End is one end of the engine or of the tunnel, as its owner observed it.
type End struct {
	At       string
	Source   string
	Phase    string
	Event    string
	Code     string
	State    string
	ExitCode *int32
	Signal   *string
	Forced   bool
}

// Build is the identity of the running build.
type Build struct {
	Schema           uint32
	Product          string
	Version          string
	BundleID         string
	UpdateChannel    string
	BuildVersion     *string
	BuiltAt          string
	SourceCommit     string
	SourceTreeDigest string
	SourceDirty      bool
	BuildID          string
}

// Runtime is the state of the desktop's runtime.
type Runtime struct {
	State    string
	Identity *string
}

// Capabilities are what the desktop can do now.
type Capabilities struct {
	NativeFilesystem bool
	NativeAgent      bool
	LiveProvider     bool
}

// Embedded are the versions of the shell that asked for the report.
type Embedded struct {
	Node     string
	Electron *string
	Chrome   *string
}

// Tasks are the counts of the current tasks.
type Tasks struct {
	Total   uint32
	Running uint32
	Waiting uint32
	Failed  uint32
}

// Report is the file of one support report. operations is nil where the report
// holds none.
func Report(facts Facts, operations *Operations, settings Settings) ([]byte, error) {
	members := []document.Pair{
		{Key: "schema", Value: 2.0},
		{Key: "kind", Value: "farol_support"},
		{Key: "generatedAt", Value: facts.GeneratedAt},
		{Key: "build", Value: facts.Build.value()},
		{Key: "runtime", Value: object(
			"state", facts.Runtime.State, "errorCode", nil, "identity", optional(facts.Runtime.Identity))},
		{Key: "capabilities", Value: object(
			"nativeFilesystem", facts.Capabilities.NativeFilesystem,
			"nativeAgent", facts.Capabilities.NativeAgent,
			"liveProvider", facts.Capabilities.LiveProvider)},
		{Key: "embedded", Value: object(
			"node", facts.Embedded.Node, "electron", optional(facts.Embedded.Electron), "chrome", optional(facts.Embedded.Chrome))},
	}
	members = append(members, facts.found()...)
	members = append(members,
		document.Pair{Key: "configuration", Value: settings.configuration()},
		document.Pair{Key: "nativeAgentVerification", Value: settings.verification()},
		document.Pair{Key: "tasks", Value: object(
			"total", float64(facts.Tasks.Total), "running", float64(facts.Tasks.Running),
			"waiting", float64(facts.Tasks.Waiting), "failed", float64(facts.Tasks.Failed), "countsFrom", "current")},
	)
	rest := document.New(members...)
	alone := append(document.Indented(rest), '\n')
	if operations != nil {
		// The limit is on the members, not on the file that holds them alone.
		if len(alone)-1 > reportBytes {
			return nil, failure.New(failure.Refused, CodeTooLarge)
		}
		return fitted(members, *operations)
	}
	if len(alone) > reportBytes {
		return nil, failure.New(failure.Refused, CodeTooLarge)
	}
	return alone, nil
}

// fitted is the report with its operations, which come oldest first. A full log
// does not fit a report: the newest entries that do are what it holds, and it
// counts the others.
func fitted(rest []document.Pair, operations Operations) ([]byte, error) {
	for omitted := 0; ; {
		members := append([]document.Pair{{Key: "operations", Value: operations.value(omitted)}}, rest...)
		content := append(document.Indented(document.New(members...)), '\n')
		excess := len(content) - totalBytes
		if excess <= 0 {
			return content, nil
		}
		left := len(operations.Entries) - omitted
		if left == 0 {
			return nil, failure.New(failure.Refused, CodeTooLarge)
		}
		// The oldest go, in proportion to what is over and a little more.
		omitted += min(left, 1+left*excess/len(content)+left/100)
	}
}

func (b Build) value() *document.Object {
	members := []any{"schema", float64(b.Schema), "product", b.Product, "version", b.Version, "bundleId", b.BundleID,
		"updateChannel", b.UpdateChannel}
	if b.BuildVersion != nil {
		members = append(members, "buildVersion", *b.BuildVersion)
	}
	return object(append(members, "builtAt", b.BuiltAt, "sourceCommit", b.SourceCommit,
		"sourceTreeDigest", b.SourceTreeDigest, "sourceDirty", b.SourceDirty, "buildId", b.BuildID)...)
}

// object is an object of the names and values given in turn.
func object(members ...any) *document.Object {
	pairs := make([]document.Pair, 0, len(members)/2)
	for i := 0; i+1 < len(members); i += 2 {
		key, _ := members[i].(string)
		pairs = append(pairs, document.Pair{Key: key, Value: members[i+1]})
	}
	return document.New(pairs...)
}

// optional is the value a pointer holds, or null.
func optional(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

// whole is the number a pointer holds, or null.
func whole(value *int64) any {
	if value == nil {
		return nil
	}
	return float64(*value)
}
