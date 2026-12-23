package evidence

import (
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

// value claims an operation as under way only from a read that lost nothing,
// and never one whose end the read holds: the desktop may have named it before
// that end was written.
func (o Operations) value() *document.Object {
	rejections := []any{}
	for _, rejection := range o.Counters.RecentRejections {
		issues := []any{}
		for _, issue := range rejection.Issues {
			issues = append(issues, object("path", issue.Path, "code", issue.Code))
		}
		rejections = append(rejections, object("kind", rejection.Kind, "issues", issues))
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
	entries := make([]any, len(o.Entries))
	for i, each := range o.Entries {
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
