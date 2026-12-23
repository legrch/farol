// Package evidence builds the support report of this computer: a small,
// content-free summary the owner saves to a file of their choice. It is an
// allowlist. Only the members named here leave, so a new field of the log or of
// the settings does not appear by itself. The bytes are the ones the report has
// always had: schema 2, two-space JSON in this order, and a final newline.
package evidence

import (
	"github.com/legrch/farol/modules/computer/domain/document"
	"github.com/legrch/farol/pkg/kernel/domain/failure"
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
	var members []document.Pair
	if operations != nil {
		members = append(members, document.Pair{Key: "operations", Value: operations.value()})
	}
	members = append(members,
		document.Pair{Key: "schema", Value: 2.0},
		document.Pair{Key: "kind", Value: "farol_support"},
		document.Pair{Key: "generatedAt", Value: facts.GeneratedAt},
		document.Pair{Key: "build", Value: facts.Build.value()},
		document.Pair{Key: "runtime", Value: object(
			"state", facts.Runtime.State, "errorCode", nil, "identity", optional(facts.Runtime.Identity))},
		document.Pair{Key: "capabilities", Value: object(
			"nativeFilesystem", facts.Capabilities.NativeFilesystem,
			"nativeAgent", facts.Capabilities.NativeAgent,
			"liveProvider", facts.Capabilities.LiveProvider)},
		document.Pair{Key: "embedded", Value: object(
			"node", facts.Embedded.Node, "electron", optional(facts.Embedded.Electron), "chrome", optional(facts.Embedded.Chrome))},
		document.Pair{Key: "configuration", Value: settings.configuration()},
		document.Pair{Key: "nativeAgentVerification", Value: settings.verification()},
		document.Pair{Key: "tasks", Value: object(
			"total", float64(facts.Tasks.Total), "running", float64(facts.Tasks.Running),
			"waiting", float64(facts.Tasks.Waiting), "failed", float64(facts.Tasks.Failed), "countsFrom", "current")},
	)
	report := document.New(members...)
	content := append(document.Indented(report), '\n')
	limit := reportBytes
	if operations != nil {
		if len(document.Indented(report.Without("operations"))) > reportBytes {
			return nil, failure.New(failure.Refused, CodeTooLarge)
		}
		limit = totalBytes
	}
	if len(content) > limit {
		return nil, failure.New(failure.Refused, CodeTooLarge)
	}
	return content, nil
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
