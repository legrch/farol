package codex

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"strings"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
)

func (c *Client) Create(parent context.Context, d clientport.Dispatch, progress func(task.Reference) error) (task.Receipt, error) {
	ctx, leave, err := c.enter(parent)
	if err != nil {
		return refused("CODEX_TASK_UNAVAILABLE"), nil
	}
	defer leave()
	i := d.Intent
	if i.Action != task.Create || !task.ID(i.OperationID) || !task.ID(i.TaskID) || !task.ID(i.Digest) || i.Binding != c.selection.Binding || i.Expected != (task.Reference{}) || !i.Parent.Valid() || !task.Text(d.Message, 8192) || strings.TrimSpace(d.Message) == "" || progress == nil {
		return refused("CODEX_TASK_INVALID"), nil
	}
	// A delegation of a Chat turn needs no proof to be sent, so this one is
	// refused by name.
	if !c.selection.FullShell || c.selection.StopOnly || !c.sendable(i) {
		return refused("TASK_CONTROL_NOT_QUALIFIED"), nil
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return refused("CODEX_TASK_INVALID"), nil
	}
	fingerprint := sha256.Sum256(raw)
	if old, ok := c.used[i.OperationID]; ok {
		if old != fingerprint {
			return refused("CODEX_OPERATION_CONFLICT"), nil
		}
		return unknown(task.Reference{}), nil
	}
	if c.blocked {
		return unknown(task.Reference{}), nil
	}
	if len(c.used) >= maxOperations {
		return refused("CODEX_OPERATION_CAPACITY"), nil
	}
	// Durable ownership is the outer Task journal. This bounded local fence is
	// additional protection, never persistent admission or permission to replay.
	c.used[i.OperationID] = fingerprint
	if c.dispatchRecheck == nil {
		c.blocked = true
		return unknown(task.Reference{}), nil
	}
	qualified, err := c.qualify(ctx)
	if err != nil {
		return refused("CODEX_SELECTION_UNAVAILABLE"), nil
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return refused(codex.SelectionChanged), nil
	}
	ref := task.Reference{}
	uncertain := func() (task.Receipt, error) { c.blocked = true; return unknown(ref), nil }
	// From a first byte even a malformed/error/lost reply cannot attest no effect.
	m, err := c.mutationRPC(ctx, "thread/start", map[string]any{
		"projectId":                  i.Binding.ProjectID,
		"cwd":                        i.Binding.Writer.Path,
		"ephemeral":                  false,
		"model":                      i.Binding.Model,
		"sandbox":                    c.selection.Sandbox,
		"approvalPolicy":             c.selection.ApprovalPolicy,
		"allowProviderModelFallback": false,
	}, i, qualified)
	if err != nil {
		return c.unanswered(err, i, ref)
	}
	id, ok := checkedThread(c.selection, m)
	if !ok {
		return uncertain()
	}
	ref.ThreadID = id
	// No turn was asked for yet: whatever changed leaves only an empty thread. A
	// thread that could not be stored binds the journal's owner, not this answer.
	if publish(progress, ref) != nil || c.current(ctx, qualified.epoch) != nil {
		return c.unanswered(errNotWritten, i, ref)
	}
	params := turnParameters(c.selection, ref.ThreadID, d)
	m, err = c.mutationRPC(ctx, "turn/start", params, i, qualified)
	if err != nil {
		return c.unanswered(err, i, ref)
	}
	turn, ok := fields.Object(m, "turn")
	turnID, haveID := fields.Text(turn, "id")
	if !ok || !haveID || !codex.Identifier(turnID) {
		return uncertain()
	}
	ref.TurnID = turnID
	if err := publish(progress, ref); err != nil {
		return uncertain()
	}
	if err := c.current(ctx, qualified.epoch); err != nil {
		return uncertain()
	}
	return task.Receipt{
		State:     task.Known,
		Reference: ref,
		Lifecycle: task.Running,
	}, nil
}

// checkedThread verifies the project and execution settings returned by start and resume.
func checkedThread(s selectionclient.Selection, m map[string]json.RawMessage) (string, bool) {
	thread, ok := fields.Object(m, "thread")
	id, haveID := fields.Text(thread, "id")
	sandbox, haveSandbox := fields.Object(m, "sandbox")
	// Codex may leave out the thread's own model, but not name another one.
	if model := thread["model"]; len(model) != 0 && string(model) != "null" && !fields.Equals(thread, "model", s.Binding.Model) {
		return "", false
	}
	if !ok || !haveID || !codex.Identifier(id) ||
		!fields.Equals(thread, "projectId", s.Binding.ProjectID) || !fields.Equals(thread, "cwd", s.Binding.Writer.Path) || !fields.Equals(m, "cwd", s.Binding.Writer.Path) || !fields.Equals(m, "model", s.Binding.Model) ||
		!fields.Equals(m, "approvalPolicy", s.ApprovalPolicy) || !haveSandbox || !fields.Equals(sandbox, "type", sandboxKind(s)) {
		return "", false
	}
	return id, true
}
