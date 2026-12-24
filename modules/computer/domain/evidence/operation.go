package evidence

import (
	"regexp"

	"github.com/legrch/farol/modules/computer/domain/audit"
	"github.com/legrch/farol/modules/computer/domain/document"
)

// Operations is the operations log as the report takes it: the retained entries
// under the current workspace names, what nobody could record, and the
// operations the desktop still has under way.
type Operations struct {
	Entries    []audit.Entry
	Counters   audit.Counters
	Corrupt    int64
	Incomplete bool
	Active     []string
}

// The shapes of what names a rejected report: words of Farol's own schema, with
// no room for a path, a command line or a sentence.
var (
	kindShape = regexp.MustCompile(`^[A-Za-z0-9_.<>-]{1,80}$`)
	pathShape = regexp.MustCompile(`^[A-Za-z0-9_#?.()…]{1,120}$`)
	codeShape = regexp.MustCompile(`^[a-z_]{1,40}$`)
)

// unrecognized stands for a value that is none Farol writes there.
const unrecognized = "unrecognized"

func shaped(value string, shape *regexp.Regexp) string {
	if shape.MatchString(value) {
		return value
	}
	return unrecognized
}

// value is the log without its omitted oldest entries, which come first.
// It claims an operation as under way only from a read that lost nothing, and
// never one whose end the read holds: the desktop may have named it before that
// end was written.
func (o Operations) value(omitted int) *document.Object {
	rejections := []any{}
	for _, rejection := range o.Counters.RecentRejections {
		issues := []any{}
		for _, issue := range rejection.Issues {
			issues = append(issues, object("path", shaped(issue.Path, pathShape), "code", shaped(issue.Code, codeShape)))
		}
		rejections = append(rejections, object("kind", shaped(rejection.Kind, kindShape), "issues", issues))
	}
	active := []any{}
	if !o.Incomplete && o.Corrupt == 0 && o.Counters.WriteFailures == 0 && o.Counters.DroppedEntries == 0 {
		ended := map[string]bool{}
		for _, each := range o.Entries {
			if each.Lifecycle != nil && each.Lifecycle.Phase == "observed" {
				ended[each.Lifecycle.ID] = true
			}
		}
		for _, id := range o.Active {
			if !ended[id] {
				active = append(active, id)
			}
		}
	}
	entries := make([]any, len(o.Entries)-omitted)
	for i, each := range o.Entries[omitted:] {
		entries[i] = entry(each)
	}
	members := []any{"unmappedCodes", float64(o.Counters.UnmappedCodes), "writeFailures", float64(o.Counters.WriteFailures),
		"droppedEntries", float64(o.Counters.DroppedEntries),
		"unrecordedUncertainEntries", float64(o.Counters.UnrecordedUncertainEntries),
		"rejectedMetadata", float64(o.Counters.RejectedMetadata), "recentRejections", rejections,
		"activeLifecycleIds", active}
	if o.Incomplete {
		members = append(members, "readIncomplete", true)
	}
	if omitted > 0 {
		members = append(members, "omittedEntries", float64(omitted))
	}
	return object(append(members, "entries", entries, "corruptLines", float64(o.Corrupt))...)
}

// entry is the allowlist of one recorded operation. Request identities, read
// diagnostics and the excerpts of a process stay on this computer.
func entry(e audit.Entry) *document.Object {
	members := []any{"id", e.ID, "at", float64(e.At), "source", e.Source, "kind", e.Kind, "target", target(e.Target),
		"outcome", e.Outcome, "code", optional(e.Code), "durationMs", whole(e.DurationMs)}
	if e.Lifecycle != nil {
		members = append(members, "lifecycle", object("id", e.Lifecycle.ID, "phase", e.Lifecycle.Phase))
	}
	if e.Execution == nil {
		return object(members...)
	}
	members = append(members, "schema", e.Schema, "operationRef", reference(e.OperationRef),
		"subjectRef", reference(e.SubjectRef), "timing", timing(e.Timing), "exit", exit(e.Exit))
	if e.NativeRefusalReason != nil {
		members = append(members, "nativeRefusalReason", *e.NativeRefusalReason)
	}
	return object(append(members, "executionFacts", facts(e.ExecutionFacts))...)
}

func target(t audit.Target) *document.Object {
	var members []any
	for _, each := range []struct {
		key   string
		value *string
	}{{"workspace", t.Workspace}, {"workspaceIdentity", t.WorkspaceIdentity}, {"relativePath", t.RelativePath},
		{"command", t.Command}, {"handle", t.Handle}, {"start", t.Start}} {
		if each.value != nil {
			members = append(members, each.key, *each.value)
		}
	}
	return object(members...)
}

// reference leaves out the backend generation.
func reference(r *audit.Reference) any {
	if r == nil {
		return nil
	}
	return object("owner", r.Owner, "operationId", r.OperationID, "buildId", r.BuildID, "runtimeId", r.RuntimeID,
		"binding", r.Binding)
}

func timing(t *audit.Timing) any {
	if t == nil {
		return nil
	}
	return object("requestedAt", float64(t.RequestedAt), "startedAt", whole(t.StartedAt), "endedAt", whole(t.EndedAt))
}

func exit(e *audit.Exit) any {
	if e == nil {
		return nil
	}
	return object("kind", e.Kind, "value", float64(e.Value))
}

func facts(f *audit.Facts) any {
	if f == nil {
		return nil
	}
	return object("rootWaited", f.RootWaited, "outputDrained", f.OutputDrained, "groupCleanup", f.GroupCleanup,
		"descendantCleanup", f.DescendantCleanup, "timedOut", f.TimedOut, "authorityLost", f.AuthorityLost)
}
