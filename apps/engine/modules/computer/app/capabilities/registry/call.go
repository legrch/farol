package registry

import (
	"context"

	"github.com/legrch/farol/apps/engine/kernel/domain/codec"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/outcome"
)

// Call is the result of tools/call as JSON: content, structuredContent and, for
// an answer that is not ok, isError. arguments may be empty for none. An error
// means that no tool was asked and that the caller owes a protocol error; every
// failure of a tool itself is a result.
func (r *connection) Call(ctx context.Context, params capabilityport.CallParams) ([]byte, error) {
	arguments := params.Arguments

	tool, ok := r.tools[params.Name]
	if !ok {
		return nil, capabilityport.ErrUnknownTool
	}
	if len(arguments) == 0 {
		arguments = []byte("{}")
	}
	value, err := document.Decode(arguments)
	input, ok := value.(*document.Object)
	if err != nil || !ok {
		return nil, capabilityport.ErrArguments
	}
	// The protocol's own reader leaves this one name out.
	input = input.Without("__proto__")
	if wrong := tool.Input.Check(input); wrong != "" {
		text := codec.QuoteUTF16(nil, "Input validation error: Invalid arguments for tool "+params.Name+": "+wrong)
		return []byte(`{"content":[{"type":"text","text":` + string(text) + `}],"isError":true}`), nil
	}
	input, _ = tool.Input.Clean(input).(*document.Object)
	off := tool.Kind == catalogue.Start && r.offer.Commands != authority.WorkspaceCommands && r.offer.Commands != authority.FullCommands
	// A start while Commands are off has an answer of its own below.
	if !off && !r.offer.Offers(tool) {
		id, err := r.deps.IDs.NewID()
		if err != nil {
			return nil, err
		}
		one := &attempt{
			registry:    r,
			tool:        tool,
			input:       input,
			id:          id,
			operationID: input.Text("operationId"),
		}
		return encoded(one.failure("refused", "connector_method_unsupported").With("message", outcome.Unoffered(tool, r.offer))), nil
	}
	input, mismatch := r.moded(tool, input)
	// Sending a start again under an ID that this connection already sent could
	// run its command twice, whatever form the call has now.
	sent := mismatch != "" && tool.Kind == catalogue.Start && r.sent(input.Text("operationId"))
	if mismatch != "" && !off && !sent {
		// Nothing was asked or recorded, so a corrected call is safe.
		return encoded(document.New(pair("status", "refused"), pair("code", "PROCESS_ACCESS_MISMATCH"), pair("retry", "corrected"), pair("message", mismatch))), nil
	}
	id, err := r.deps.IDs.NewID()
	if err != nil {
		return nil, err
	}
	one := &attempt{
		registry:    r,
		tool:        tool,
		input:       input,
		id:          id,
		operationID: input.Text("operationId"),
	}
	switch {
	case off:
		return encoded(one.failure("refused", "AUTHORITY_COMMAND_DENIED").With("message", outcome.Withheld(r.offer.ShellRefusal))), nil
	case sent:
		return encoded(one.failure("unknown", "PROCESS_OUTCOME_UNKNOWN")), nil
	}
	one.end = r.log.Begin(one.recorded())
	return encoded(r.session.Gate.Pass(ctx, one)), nil
}

// encoded is one answer, given twice, which about doubles its bytes: a client
// that takes no structured content reads the text.
func encoded(answer *document.Object) []byte {
	raw := document.Compact(answer)
	out := codec.QuoteUTF16([]byte(`{"content":[{"type":"text","text":`), string(raw))
	out = append(append(out, `}],"structuredContent":`...), raw...)
	if answer.Text("status") != "ok" {
		out = append(out, `,"isError":true`...)
	}
	return append(out, '}')
}
