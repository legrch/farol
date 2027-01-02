package registry

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	repoport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/chat/domain"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/conversation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
	"github.com/legrch/farol/pkg/clock"
)

// The schema of the file is tests/support/live-tasks.ts over the product task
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
func encode(state conversation.Stored, at time.Time) ([]byte, error) {
	state, err := judged(state)
	if err != nil {
		return nil, err
	}
	updated, ok := clock.Stamp(at)
	if !ok {
		return nil, domain.ErrConversationValue
	}
	tasks := make([]any, len(state.Tasks))
	for i, task := range state.Tasks {
		tasks[i] = taskFields(task)
	}
	document := fields{{"schema", uint64(1)}, {"revision", state.Revision}, {"tasks", tasks}, {"updatedAt", updated}}
	return append(write(nil, document, ""), '\n'), nil
}

// judged returns the state as the file holds it. It does not refuse two tasks
// of one identity: the file's schema does not, and Rehydrate does.
func judged(state conversation.Stored) (conversation.Stored, error) {
	if state.Revision > maxInteger {
		return conversation.Stored{}, domain.ErrRevision
	}
	if len(state.Tasks) > conversation.Capacity {
		return conversation.Stored{}, domain.ErrCapacity
	}
	tasks := slices.Clone(state.Tasks)
	for i, task := range tasks {
		// Rehydrating one task alone is the domain's judgement of its values. It
		// also reads a running turn and an owing Agent as unknown, which a codec
		// must not.
		alone, err := conversation.Registry{}.Rehydrate(conversation.Stored{Tasks: []conversation.Tab{task}})
		if err != nil {
			return conversation.Stored{}, err
		}
		tasks[i] = alone.Stored().Tasks[0]
		tasks[i].Lifecycle, tasks[i].Agent = task.Lifecycle, task.Agent
	}
	return conversation.Stored{
		Revision: state.Revision,
		Tasks:    tasks,
	}, nil
}

func taskFields(t conversation.Tab) fields {
	document := fields{
		{"taskId", t.ID}, {"sessionId", t.SessionID}, {"turnId", t.TurnID}, {"label", t.Label},
		{"provider", "chatgpt"},
		{"requestedModel", nullable(t.RequestedModel)}, {"observedModel", nullable(t.ObservedModel)},
		{"requestedMode", nullable(t.RequestedMode)}, {"observedMode", nullable(t.ObservedMode)},
		{"hasComputer", t.HasComputer}, {"pinned", t.Pinned}, {"lifecycle", string(t.Lifecycle)},
	}
	switch agent := t.Agent; agent.Presence {
	case conversation.Cleared:
		document = append(document, field{"agent", nil})
	case conversation.Reported:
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
	case conversation.Cleared:
		document = append(document, field{"context", nil})
	case conversation.Reported:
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
func decode(data []byte) (conversation.Stored, error) {
	value, ok := codec.Parse(data)
	var r reader
	root := r.object(value, []string{"schema", "revision", "tasks", "updatedAt"})
	list, isList := root["tasks"].([]any)
	state := conversation.Stored{
		Revision: r.integer(root["revision"]),
		Tasks:    make([]conversation.Tab, len(list)),
	}
	schema := r.integer(root["schema"])
	updated := r.text(root["updatedAt"])
	for i, each := range list {
		state.Tasks[i] = r.task(each)
	}
	// The time of the last write is read back only as it was spelled.
	_, dated := clock.Unstamp(updated)
	if !ok || !isList || r.bad || schema != 1 || !dated {
		return conversation.Stored{}, repoport.ErrRegistryCorrupt
	}
	state, err := judged(state)
	if err != nil {
		return conversation.Stored{}, errors.Join(repoport.ErrRegistryCorrupt, err)
	}
	return state, nil
}

// reader takes values out of a parsed document and remembers any that did not
// have the schema's shape.
type reader struct {
	bad bool
}

// object takes a strict object: every required key, and no key that is neither
// required nor optional.
func (r *reader) object(value any, required []string, optional ...string) map[string]any {
	object, ok := value.(codec.Object)
	members := make(map[string]any, len(object))
	for _, member := range object {
		members[member.Name] = member.Value
	}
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
	n, ok := value.(float64)
	if !ok || n != math.Trunc(n) || n < 0 || n > maxInteger {
		r.bad = true
		return 0
	}
	return uint64(n)
}

func (r *reader) task(value any) conversation.Tab {
	o := r.object(value, taskKeys, "agent", "context")
	r.bad = r.bad || r.text(o["provider"]) != "chatgpt"
	task := conversation.Tab{
		ID:              r.text(o["taskId"]),
		SessionID:       r.text(o["sessionId"]),
		TurnID:          r.text(o["turnId"]),
		Label:           r.text(o["label"]),
		RequestedModel:  r.nullable(o["requestedModel"]),
		ObservedModel:   r.nullable(o["observedModel"]),
		RequestedMode:   r.nullable(o["requestedMode"]),
		ObservedMode:    r.nullable(o["observedMode"]),
		HasComputer:     r.flag(o["hasComputer"]),
		Pinned:          r.flag(o["pinned"]),
		Lifecycle:       conversation.Lifecycle(r.text(o["lifecycle"])),
		ConversationURL: r.nullable(o["conversationUrl"]),
	}
	if summary, found := o["agent"]; found {
		task.Agent.Presence = conversation.Cleared
		if summary != nil {
			a := r.object(summary, agentKeys, "assignmentBindingSha256", "observation")
			task.Agent = conversation.AgentSummary{
				Presence:        conversation.Reported,
				Binding:         r.optional(a, "assignmentBindingSha256"),
				Phase:           conversation.AgentPhase(r.text(a["phase"])),
				WorkspaceID:     r.text(a["workspaceId"]),
				Delivery:        conversation.Delivery(r.text(a["parentDelivery"])),
				Enforcement:     conversation.Enforcement(r.text(a["workspaceEnforcement"])),
				ResultAvailable: r.flag(a["resultAvailable"]),
				Observation:     conversation.Observation(r.optional(a, "observation")),
			}
		}
	}
	if summary, found := o["context"]; found {
		task.Context.Presence = conversation.Cleared
		if summary != nil {
			c := r.object(summary, contextKeys)
			task.Context = conversation.ContextSummary{
				Presence: conversation.Reported,
				Epoch:    r.integer(c["epoch"]),
				Phase:    session.Phase(r.text(c["phase"])),
				Source:   session.Source(r.nullable(c["source"])),
				Code:     r.nullable(c["code"]),
			}
		}
	}
	return task
}
