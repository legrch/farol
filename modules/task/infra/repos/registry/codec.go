package registry

import (
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/modules/task/app/ports/repo"
	"github.com/legrch/farol/modules/task/domain/registry"
)

// The schema of the file is apps/desktop/task/record.ts over the product task
// contract: strict objects, keys in schema order. The values are judged by the
// domain; this file holds only what a value cannot say: the shape of the
// document, and an empty string where the domain reads it as none.

// maxInteger is the largest integer a JavaScript reader reads exactly.
const maxInteger = 1<<53 - 1

var (
	taskKeys = []string{
		"taskId", "sessionId", "turnId", "label", "provider", "requestedModel", "observedModel",
		"requestedMode", "observedMode", "hasComputer", "pinned", "lifecycle", "conversationUrl",
	}
	agentKeys   = []string{"phase", "workspaceId", "parentDelivery", "workspaceEnforcement", "resultAvailable"}
	contextKeys = []string{"epoch", "phase", "source", "code"}
)

// encode returns the bytes of the file, or the domain's refusal of the state.
func encode(state registry.Stored, at time.Time) ([]byte, error) {
	state, err := judged(state)
	if err != nil {
		return nil, err
	}
	updated, ok := stamp(at)
	if !ok {
		return nil, registry.ErrValue
	}
	tasks := make([]any, len(state.Tasks))
	for i, task := range state.Tasks {
		tasks[i] = taskFields(task)
	}
	document := fields{{"schema", uint64(1)}, {"revision", state.Revision}, {"tasks", tasks}, {"updatedAt", updated}}
	return append(write(nil, document, ""), '\n'), nil
}

// judged returns the state as the file holds it. It does not refuse two tasks
// of one identity: the file's schema does not, and restore does.
func judged(state registry.Stored) (registry.Stored, error) {
	if state.Revision > maxInteger {
		return registry.Stored{}, registry.ErrRevision
	}
	if len(state.Tasks) > registry.Capacity {
		return registry.Stored{}, registry.ErrCapacity
	}
	tasks := slices.Clone(state.Tasks)
	for i, task := range tasks {
		// Restoring one task alone is the domain's judgement of its values. It
		// also reads a running turn as unknown, which a codec must not.
		alone, err := registry.Registry{}.Restore(registry.Stored{Tasks: []registry.Task{task}})
		if err != nil {
			return registry.Stored{}, err
		}
		tasks[i] = alone.Stored().Tasks[0]
		tasks[i].Lifecycle = task.Lifecycle
	}
	return registry.Stored{Revision: state.Revision, Tasks: tasks}, nil
}

func taskFields(t registry.Task) fields {
	document := fields{
		{"taskId", t.ID}, {"sessionId", t.SessionID}, {"turnId", t.TurnID}, {"label", t.Label},
		{"provider", "chatgpt"},
		{"requestedModel", nullable(t.RequestedModel)}, {"observedModel", nullable(t.ObservedModel)},
		{"requestedMode", nullable(t.RequestedMode)}, {"observedMode", nullable(t.ObservedMode)},
		{"hasComputer", t.HasComputer}, {"pinned", t.Pinned}, {"lifecycle", string(t.Lifecycle)},
	}
	switch agent := t.Agent; agent.Presence {
	case registry.Cleared:
		document = append(document, field{"agent", nil})
	case registry.Reported:
		var summary fields
		if agent.Binding != "" {
			summary = append(summary, field{"assignmentBindingSha256", agent.Binding})
		}
		summary = append(summary,
			field{"phase", string(agent.Phase)}, field{"workspaceId", agent.WorkspaceID},
			field{"parentDelivery", string(agent.Delivery)},
			field{"workspaceEnforcement", string(agent.Enforcement)},
			field{"resultAvailable", agent.ResultAvailable})
		if agent.Observation != "" {
			summary = append(summary, field{"observation", string(agent.Observation)})
		}
		document = append(document, field{"agent", summary})
	}
	switch context := t.Context; context.Presence {
	case registry.Cleared:
		document = append(document, field{"context", nil})
	case registry.Reported:
		document = append(document, field{"context", fields{
			{"epoch", context.Epoch}, {"phase", string(context.Phase)},
			{"source", nullable(string(context.Source))}, {"code", nullable(context.Code)},
		}})
	}
	return append(document, field{"conversationUrl", nullable(t.ConversationURL)})
}

func nullable(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// decode accepts exactly what the TypeScript store accepts.
func decode(data []byte) (registry.Stored, error) {
	value, ok := parse(data)
	var r reader
	root := r.object(value, []string{"schema", "revision", "tasks", "updatedAt"})
	list, isList := root["tasks"].([]any)
	state := registry.Stored{Revision: r.integer(root["revision"]), Tasks: make([]registry.Task, len(list))}
	schema := r.integer(root["schema"])
	updated := r.text(root["updatedAt"])
	for i, each := range list {
		state.Tasks[i] = r.task(each)
	}
	if !ok || !isList || r.bad || schema != 1 || !stamped(updated) {
		return registry.Stored{}, repo.ErrRegistryCorrupt
	}
	state, err := judged(state)
	if err != nil {
		return registry.Stored{}, errors.Join(repo.ErrRegistryCorrupt, err)
	}
	return state, nil
}

// reader takes values out of a parsed document and remembers any that did not
// have the schema's shape.
type reader struct{ bad bool }

// object takes a strict object: every required key, and no key that is neither
// required nor optional.
func (r *reader) object(value any, required []string, optional ...string) map[string]any {
	members, ok := value.(map[string]any)
	known := 0
	for _, key := range required {
		if _, found := members[key]; found {
			known++
		}
	}
	ok = ok && known == len(required)
	for _, key := range optional {
		if _, found := members[key]; found {
			known++
		}
	}
	r.bad = r.bad || !ok || known != len(members)
	return members
}

func (r *reader) text(value any) string {
	text, ok := value.(string)
	r.bad = r.bad || !ok
	return text
}

// filled takes a string that stands for something: the domain reads an empty
// one as none, which the schema never writes so.
func (r *reader) filled(value any) string {
	text := r.text(value)
	r.bad = r.bad || text == ""
	return text
}

func (r *reader) nullable(value any) string {
	if value == nil {
		return ""
	}
	return r.filled(value)
}

func (r *reader) optional(members map[string]any, key string) string {
	value, found := members[key]
	if !found {
		return ""
	}
	return r.filled(value)
}

func (r *reader) flag(value any) bool {
	flag, ok := value.(bool)
	r.bad = r.bad || !ok
	return flag
}

// integer judges a number by its value, as JavaScript does: 1.0, 1e2 and -0 are
// integers.
func (r *reader) integer(value any) uint64 {
	text, ok := value.(number)
	n, err := strconv.ParseFloat(string(text), 64)
	if !ok || err != nil || n != math.Trunc(n) || n < 0 || n > maxInteger {
		r.bad = true
		return 0
	}
	return uint64(n)
}

func (r *reader) task(value any) registry.Task {
	o := r.object(value, taskKeys, "agent", "context")
	r.bad = r.bad || r.text(o["provider"]) != "chatgpt"
	task := registry.Task{
		ID: r.text(o["taskId"]), SessionID: r.text(o["sessionId"]), TurnID: r.text(o["turnId"]),
		Label:          r.text(o["label"]),
		RequestedModel: r.nullable(o["requestedModel"]), ObservedModel: r.nullable(o["observedModel"]),
		RequestedMode: r.nullable(o["requestedMode"]), ObservedMode: r.nullable(o["observedMode"]),
		HasComputer: r.flag(o["hasComputer"]), Pinned: r.flag(o["pinned"]),
		Lifecycle:       registry.Lifecycle(r.text(o["lifecycle"])),
		ConversationURL: r.nullable(o["conversationUrl"]),
	}
	if summary, found := o["agent"]; found {
		task.Agent.Presence = registry.Cleared
		if summary != nil {
			a := r.object(summary, agentKeys, "assignmentBindingSha256", "observation")
			task.Agent = registry.AgentSummary{
				Presence: registry.Reported, Binding: r.optional(a, "assignmentBindingSha256"),
				Phase: registry.AgentPhase(r.text(a["phase"])), WorkspaceID: r.text(a["workspaceId"]),
				Delivery:        registry.Delivery(r.text(a["parentDelivery"])),
				Enforcement:     registry.Enforcement(r.text(a["workspaceEnforcement"])),
				ResultAvailable: r.flag(a["resultAvailable"]),
				Observation:     registry.Observation(r.optional(a, "observation")),
			}
		}
	}
	if summary, found := o["context"]; found {
		task.Context.Presence = registry.Cleared
		if summary != nil {
			c := r.object(summary, contextKeys)
			task.Context = registry.ContextSummary{
				Presence: registry.Reported, Epoch: r.integer(c["epoch"]),
				Phase:  registry.ContextStage(r.text(c["phase"])),
				Source: registry.Source(r.nullable(c["source"])), Code: r.nullable(c["code"]),
			}
		}
	}
	return task
}

// The time of the last write is JavaScript's Date.toISOString, and only that
// spelling is read back.
const (
	stampLayout = "-01-02T15:04:05.000Z"
	// stampRange is the largest distance from 1970 that a Date holds, in
	// milliseconds.
	stampRange = 8_640_000_000_000_000
)

func stamp(at time.Time) (string, bool) {
	millis := at.UnixMilli()
	if millis < -stampRange || millis > stampRange {
		return "", false
	}
	at = time.UnixMilli(millis).UTC()
	year := strconv.Itoa(at.Year())
	digits, sign, width := strings.TrimPrefix(year, "-"), "", 4
	if at.Year() < 0 || at.Year() > 9999 {
		sign, width = "+", 6
		if at.Year() < 0 {
			sign = "-"
		}
	}
	return sign + strings.Repeat("0", max(0, width-len(digits))) + digits + at.Format(stampLayout), true
}

// stamped reports the one spelling stamp gives the time a string names.
func stamped(value string) bool {
	width := 4
	if strings.HasPrefix(value, "+") || strings.HasPrefix(value, "-") {
		width = 7
	}
	if len(value) < width {
		return false
	}
	year, yearErr := strconv.Atoi(value[:width])
	rest, restErr := time.Parse(stampLayout, value[width:])
	if yearErr != nil || restErr != nil {
		return false
	}
	// A day the month does not have moves into the next one, and then differs.
	text, ok := stamp(time.Date(year, rest.Month(), rest.Day(), rest.Hour(), rest.Minute(), rest.Second(), rest.Nanosecond(), time.UTC))
	return ok && text == value
}
