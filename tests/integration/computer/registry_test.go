//go:build darwin || linux

package computer_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/legrch/netgex/command"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	dispatchcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/dispatch"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	servercli "github.com/legrch/farol/apps/engine/modules/computer/inbound/cli/server"
	connectorclient "github.com/legrch/farol/apps/engine/modules/computer/infra/clients/connector"
	"github.com/legrch/farol/pkg/clock"
)

// goServer is the Go server with the two tools of the recorded transcripts.
func goServer() command.Command {
	opener, err := dispatchcap.New(dispatchcap.Deps{
		Entry:       connectorclient.Entry{Timers: clock.System{}},
		Tools:       fixtures{},
		Timers:      clock.System{},
		WithTimeout: context.WithTimeout,
	})
	if err != nil {
		panic(err)
	}
	return servercli.New(opener)
}

func serveUnderTest(args []string) int {
	return goServer().Run(args, os.Stdin, os.Stdout, os.Stderr)
}

type fixtures struct{}

func (fixtures) Open(_ context.Context, session capabilityport.ToolSession) (*capabilityport.ToolOpenResult, error) {
	return &capabilityport.ToolOpenResult{
		Registry: fixtureTools{session},
		Settle:   func(context.Context) {},
	}, nil
}

type fixtureTools struct {
	capabilityport.ToolSession
}

func (fixtureTools) List() []byte {
	const schema, annotations = `"inputSchema":{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":`,
		`,"additionalProperties":false},"annotations":{"readOnlyHint":%t,"destructiveHint":false,"idempotentHint":true,"openWorldHint":false}}`
	read := fmt.Sprintf(`{"name":"fixture_read","title":"Read a fixture","description":"Reads <one> & changes nothing.",`+
		schema+`{"text":{"type":"string"}},"required":["text"]`+annotations, true)
	effect := fmt.Sprintf(`{"name":"fixture_effect","title":"Have an effect","description":"Has one effect.",`+
		schema+`{"operationId":{"type":"string","minLength":1,"maxLength":120},"text":{"type":"string"}},"required":["operationId","text"]`+annotations, false)
	return []byte(`{"tools":[` + read + "," + effect + "]}")
}

func (t fixtureTools) Call(ctx context.Context, params capabilityport.CallParams) ([]byte, error) {
	name := params.Name

	if name != "fixture_read" && name != "fixture_effect" {
		return nil, capabilityport.ErrUnknownTool
	}
	var given map[string]any
	_ = json.Unmarshal(params.Arguments, &given)
	work := fixtureWork{
		session: t.ToolSession,
		name:    name,
	}
	for _, field := range []struct {
		name string
		into *string
	}{{"operationId", &work.operation}, {"text", &work.text}} {
		if field.name == "operationId" && name != "fixture_effect" {
			continue
		}
		value, ok := given[field.name].(string)
		if !ok {
			kind := "undefined"
			if given[field.name] != nil {
				kind = "number"
			}
			return invalid(name, field.name+": Invalid input: expected string, received "+kind)
		}
		*field.into = value
	}
	if _, more := given["more"]; more {
		return invalid(name, `Unrecognized key: "more"`)
	}
	id, err := connectorclient.IDs{}.NewID()
	if err != nil {
		return nil, err
	}
	work.id = id
	answer := t.Gate.Pass(ctx, work)
	result := document.New(pair("content", []any{document.New(pair("type", "text"), pair("text", string(document.Compact(answer))))}), pair("structuredContent", answer))
	if answer.Text("status") != "ok" {
		result = result.With("isError", true)
	}
	return document.Compact(result), nil
}

func invalid(name, problem string) ([]byte, error) {
	text := "Input validation error: Invalid arguments for tool " + name + ": " + problem
	return document.Compact(document.New(pair("content", []any{document.New(pair("type", "text"), pair("text", text))}), pair("isError", true))), nil
}

type fixtureWork struct {
	session   capabilityport.ToolSession
	id        string
	name      string
	operation string
	text      string
}

func (w fixtureWork) Effect() capabilityport.ToolEffect {
	effect := w.operation != ""
	return capabilityport.ToolEffect{
		Effect:      effect,
		Changes:     effect,
		Family:      w.name,
		OperationID: w.operation,
	}
}

func (w fixtureWork) Run(ctx context.Context, attempt capabilityport.ToolAttempt) *document.Object {
	method := "computer.workspace.list"
	if w.operation != "" {
		method = "computer.workspace.write"
	}
	got, err := w.session.Member.Call(ctx, clientport.MemberCall{
		Method:      method,
		OperationID: w.operation,
		Body:        document.Compact(document.New(pair("text", w.text))),
	})
	var fault *failure.Error
	switch {
	case errors.As(err, &fault) && fault.Kind() == failure.Unknown:
		return w.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  "unknown",
			Code:    fault.Code(),
		})
	case errors.As(err, &fault) && (w.operation != "" || fault.Kind() == failure.Refused):
		return w.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  "refused",
			Code:    fault.Code(),
		})
	case errors.As(err, &fault):
		return w.Fail(capabilityport.FailParams{
			Attempt: attempt,
			Status:  "unavailable",
			Code:    fault.Code(),
		})
	}
	answer := document.New(append([]document.Pair{pair("status", got.Status)}, w.named()...)...)
	if got.Code != "" {
		answer = answer.With("code", got.Code)
	}
	if got.Data != nil {
		data, _ := document.Decode(got.Data)
		answer = answer.With("data", data)
	}
	if got.Status != "ok" {
		answer = answer.With("resent", attempt.Resent)
	}
	return answer
}

func (w fixtureWork) Fail(params capabilityport.FailParams) *document.Object {
	return document.New(append(w.named(), pair("status", params.Status), pair("code", params.Code), pair("retry", "never"), pair("resent", params.Attempt.Resent))...)
}

func (fixtureWork) Finish(_ context.Context, params capabilityport.ToolFinishParams) *document.Object {
	return params.Answer
}

// named is whose call it is and which effect it names.
func (w fixtureWork) named() []document.Pair {
	binding := w.session.Launch.Opened.Endpoint.Binding
	pairs := []document.Pair{pair("requestId", w.id), pair("context", document.New(pair("profileId", binding.ProfileID), pair("backendGeneration", binding.BackendGeneration)))}
	if w.operation != "" {
		pairs = append(pairs, pair("operationId", w.operation))
	}
	return pairs
}

func pair(key string, value any) document.Pair {
	return document.Pair{
		Key:   key,
		Value: value,
	}
}
