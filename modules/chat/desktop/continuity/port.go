package continuity

// The pages, the fence and the host codec of the desktop app, as the context
// use cases ask them.

import (
	"context"
	"encoding/base64"
	"time"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/chat/app/ports/client"
	"github.com/legrch/farol/modules/chat/domain/session"
)

type desk struct {
	queue   *queue
	uploads *uploads
	// stop ends what has no caller's context.
	stop context.Context
}

var (
	_ client.ContextPages  = desk{}
	_ client.ContextFences = desk{}
	_ client.ContextCodec  = desk{}
)

func optional(value string) *string {
	if value == "" {
		return nil
	}
	return &value
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func truth(value *bool) bool { return value != nil && *value }

// ask puts one ask and waits for an answer the desktop could give.
func (d desk) ask(ctx context.Context, out *question, bound time.Duration) (wire.ChatSessionAnswer, error) {
	answer, err := d.queue.put(ctx, out, bound)
	if err == nil && truth(answer.Failed) {
		err = errLost
	}
	return answer, err
}

func (d desk) quick(ctx context.Context, ask wire.ChatSessionAsk) (wire.ChatSessionAnswer, error) {
	return d.ask(ctx, &question{ask: ask}, d.queue.quickWait)
}

func pageAsk(kind string, ref client.PageRef) wire.ChatSessionAsk {
	source := string(ref.Source)
	return wire.ChatSessionAsk{Kind: kind, Operation: optional(ref.OperationID), Task: optional(ref.Binding.TaskID),
		Source: &source, Url: optional(ref.URL)}
}

// withOriginal is an ask about a kept original, whose history is read by parts.
func withOriginal(ask wire.ChatSessionAsk, original session.Original) *question {
	history := session.Encode(original.History)
	source, variant, length := string(original.Source), string(original.Variant), uint32(len(history))
	ask.Operation, ask.Task = optional(original.OperationID), optional(original.Binding.TaskID)
	ask.Source, ask.Variant, ask.Boundary, ask.Length = &source, &variant, optional(original.SourceBoundary), &length
	return &question{ask: ask, blob: history}
}

func (d desk) Check(ctx context.Context, original session.Original) (string, error) {
	answer, err := d.ask(ctx, withOriginal(wire.ChatSessionAsk{Kind: "check"}, original), d.queue.quickWait)
	return text(answer.Code), err
}

func (d desk) Open(ctx context.Context, ref client.PageRef) (client.PageView, bool, error) {
	answer, err := d.quick(ctx, pageAsk("open", ref))
	if err != nil {
		return client.PageView{}, false, err
	}
	return client.PageView{Current: text(answer.Current), Retained: text(answer.Retained)}, truth(answer.Found), nil
}

// turn reads what a page said of a summary turn. A completed one carries its
// output and the facts of the history in an upload of the ask.
func (d desk) turn(ctx context.Context, out *question) (client.PageAnswer, error) {
	answer, err := d.ask(ctx, out, 0)
	if err != nil {
		return client.PageAnswer{}, err
	}
	said := client.PageAnswer{State: client.PageState(text(answer.State)), Code: text(answer.Code),
		Turn: client.PageTurn{UserID: text(answer.UserId), AssistantID: text(answer.AssistantId), URL: text(answer.Url)}}
	if said.State != client.PageCompleted {
		return said, nil
	}
	data, ok := d.uploads.take(text(answer.Upload), askKey(out.ask.Ask))
	if !ok {
		return client.PageAnswer{}, errLost
	}
	if said.Output, said.Facts, ok = readOutput(data); !ok {
		return client.PageAnswer{}, errLost
	}
	return said, nil
}

func askKey(ask string) string { return "ask:" + ask }

func (d desk) Send(ctx context.Context, ref client.PageRef, original session.Original, note func(client.PageTurn) error) (client.PageAnswer, error) {
	ask := pageAsk("submit", ref)
	out := withOriginal(ask, original)
	out.note = note
	return d.turn(ctx, out)
}

func (d desk) Observe(ctx context.Context, ref client.PageRef, original session.Original, turn client.PageTurn) (client.PageAnswer, error) {
	ask := pageAsk("observe", ref)
	ask.UserId, ask.AssistantId = optional(turn.UserID), optional(turn.AssistantID)
	return d.turn(ctx, withOriginal(ask, original))
}

func (d desk) Reset(ctx context.Context, ref client.PageRef) (bool, error) {
	answer, err := d.quick(ctx, pageAsk("reset", ref))
	return truth(answer.Reset), err
}

func (d desk) Dispose(ctx context.Context, ref client.PageRef) error {
	_, err := d.quick(ctx, pageAsk("dispose", ref))
	return err
}

func (d desk) Raise(ctx context.Context, operation, task string) error {
	_, err := d.quick(ctx, wire.ChatSessionAsk{Kind: "raise", Operation: &operation, Task: &task})
	return err
}

func (d desk) Lower(ctx context.Context, operation string) error {
	_, err := d.quick(ctx, wire.ChatSessionAsk{Kind: "lower", Operation: &operation})
	return err
}

func (d desk) Release(ctx context.Context, task string) error {
	_, err := d.quick(ctx, wire.ChatSessionAsk{Kind: "release", Task: &task})
	return err
}

// fencedMaximum bounds one reconcile. More open summaries than it are not cut:
// the reconcile fails and the sentinel holds the connector closed.
const fencedMaximum = 2048

func (d desk) Reconcile(ctx context.Context, open []client.FencedSummary) error {
	if len(open) > fencedMaximum {
		return errLost
	}
	fenced := make([]wire.ChatSessionFenced, 0, len(open))
	for _, summary := range open {
		fenced = append(fenced, wire.ChatSessionFenced{Operation: summary.OperationID, Task: summary.TaskID})
	}
	_, err := d.quick(ctx, wire.ChatSessionAsk{Kind: "reconcile", Fenced: &fenced})
	return err
}

func spelled(value any) *string {
	encoded := base64.StdEncoding.EncodeToString(session.Encode(value))
	return &encoded
}

// Build asks the desktop whether the host can take a checkpoint in place of its
// history. The replacement itself is built from the checkpoint by whoever takes
// the answer, so the checkpoint is what this returns.
func (d desk) Build(_ session.HostCompaction, checkpoint session.Envelope, _ session.HandoffLimits) (any, string, error) {
	value := checkpoint.Value()
	operation, task := checkpoint.OperationID, checkpoint.Binding.TaskID
	answer, err := d.quick(d.stop, wire.ChatSessionAsk{Kind: "handoff", Operation: optional(operation), Task: optional(task), Checkpoint: spelled(value)})
	if err != nil {
		return nil, "", err
	}
	return value, text(answer.Code), nil
}

// readOutput reads the upload of a completed turn.
func readOutput(data []byte) (string, session.Facts, bool) {
	var facts session.Facts
	value, ok := session.Parse(data)
	if !ok {
		return "", facts, false
	}
	top, ok := session.Fields(value, "output", "facts")
	if !ok {
		return "", facts, false
	}
	output, ok := top["output"].(string)
	if !ok {
		return "", facts, false
	}
	f, ok := session.Fields(top["facts"], "receipts", "carriedWork", "unresolved")
	if !ok {
		return "", facts, false
	}
	valid := true
	list := func(value any) []any {
		items, ok := value.([]any)
		valid = valid && ok
		return items
	}
	word := func(value any) string {
		text, ok := value.(string)
		valid = valid && ok
		return text
	}
	words := func(value any) []string {
		var out []string
		for _, item := range list(value) {
			out = append(out, word(item))
		}
		return out
	}
	record := func(value any, first, second string) (any, any) {
		fields, ok := session.Fields(value, first, second)
		valid = valid && ok
		return fields[first], fields[second]
	}
	facts.Receipts = words(f["receipts"])
	for _, item := range list(f["carriedWork"]) {
		description, refs := record(item, "description", "evidenceRefs")
		facts.CarriedWork = append(facts.CarriedWork, session.Evidence{Description: word(description), EvidenceRefs: words(refs)})
	}
	for _, item := range list(f["unresolved"]) {
		operation, description := record(item, "operationRef", "description")
		facts.Unresolved = append(facts.Unresolved, session.Unresolved{OperationRef: word(operation), Description: word(description)})
	}
	return output, facts, valid
}
