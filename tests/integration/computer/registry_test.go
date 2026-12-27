//go:build darwin || linux

package computer_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/app/services/dispatch"
	"github.com/legrch/farol/apps/engine/modules/computer/command/server"
	"github.com/legrch/farol/apps/engine/modules/computer/infra/connector"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/netgex/command"
)

// goServer is the Go server with the two tools that bundle.mjs gives the
// JavaScript one.
func goServer() command.Command {
	return server.New(dispatch.New(dispatch.Dependencies{Entry: connector.Entry{}, Tools: fixtures{}, Timers: clock.System{}}))
}

func serveUnderTest(args []string) int {
	return goServer().Run(args, os.Stdin, os.Stdout, os.Stderr)
}

type fixtures struct{}

func (fixtures) Open(_ context.Context, session capability.ToolSession) (capability.ToolRegistry, func(context.Context), error) {
	return fixtureTools{session}, func(context.Context) {}, nil
}

type fixtureTools struct{ capability.ToolSession }

func (fixtureTools) List([]string) []capability.Tool {
	const schema, annotations = `"inputSchema":{"type":"object","$schema":"https://json-schema.org/draft/2020-12/schema","properties":`,
		`,"additionalProperties":false},"annotations":{"readOnlyHint":%t,"destructiveHint":false,"idempotentHint":true,"openWorldHint":false}}`
	return []capability.Tool{
		{Name: "fixture_read", Definition: fmt.Appendf(nil, `{"name":"fixture_read","title":"Read a fixture","description":"Reads <one> & changes nothing.",`+
			schema+`{"text":{"type":"string"}},"required":["text"]`+annotations, true)},
		{Name: "fixture_effect", Definition: fmt.Appendf(nil, `{"name":"fixture_effect","title":"Have an effect","description":"Has one effect.",`+
			schema+`{"operationId":{"type":"string","minLength":1,"maxLength":120},"text":{"type":"string"}},"required":["operationId","text"]`+annotations, false)},
	}
}

func (t fixtureTools) Call(ctx context.Context, name string, arguments []byte) capability.ToolResult {
	var given map[string]any
	_ = json.Unmarshal(arguments, &given)
	work := fixtureWork{session: t.ToolSession, name: name}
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
	answer := t.Gate.Pass(ctx, work)
	return capability.ToolResult{Body: answer.Body, Failed: answer.Status != "ok"}
}

func invalid(name, problem string) capability.ToolResult {
	return capability.ToolResult{Problem: "Input validation error: Invalid arguments for tool " + name + ": " + problem}
}

type fixtureWork struct {
	session               capability.ToolSession
	name, operation, text string
}

func (w fixtureWork) Effect() capability.ToolEffect {
	effect := w.operation != ""
	return capability.ToolEffect{Effect: effect, Changes: effect, Family: w.name, OperationID: w.operation}
}

func (w fixtureWork) Run(ctx context.Context, attempt capability.ToolAttempt) (capability.ToolAnswer, error) {
	method := "computer.workspace.list"
	if w.operation != "" {
		method = "computer.workspace.write"
	}
	got, err := w.session.Member.Call(ctx, client.MemberCall{Method: method, OperationID: w.operation, Body: spelled(map[string]string{"text": w.text})})
	if err != nil {
		return capability.ToolAnswer{}, err
	}
	body := member("status", got.Status) + w.call(attempt) + w.named()
	if got.Code != "" {
		body += member("code", got.Code)
	}
	if got.Data != nil {
		var data any
		_ = json.Unmarshal(got.Data, &data)
		body += member("data", data)
	}
	if got.Status != "ok" {
		body += member("resent", attempt.Resent)
	}
	return capability.ToolAnswer{Status: got.Status, Code: got.Code, HasData: got.Data != nil, Body: document(body)}, nil
}

func (w fixtureWork) Fail(attempt capability.ToolAttempt, status, code string) capability.ToolAnswer {
	return capability.ToolAnswer{Status: status, Code: code, Body: document(w.call(attempt) + w.named() + member("status", status) +
		member("code", code) + member("retry", "never") + member("resent", attempt.Resent))}
}

func (fixtureWork) Finish(_ context.Context, _ capability.ToolAttempt, answer capability.ToolAnswer) capability.ToolAnswer {
	return answer
}

func (w fixtureWork) call(attempt capability.ToolAttempt) string {
	return member("requestId", attempt.RequestID) + `"context":{` + member("profileId", w.session.Binding.ProfileID) +
		strings.TrimSuffix(member("backendGeneration", w.session.Binding.BackendGeneration), ",") + `},`
}

func (w fixtureWork) named() string {
	if w.operation == "" {
		return ""
	}
	return member("operationId", w.operation)
}

func member(name string, value any) string { return `"` + name + `":` + string(spelled(value)) + `,` }

func document(members string) []byte { return []byte("{" + strings.TrimSuffix(members, ",") + "}") }

// spelled is JSON as JavaScript spells it.
func spelled(value any) []byte {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		panic(err)
	}
	return bytes.ReplaceAll(bytes.TrimSpace(out.Bytes()), []byte(`\u2028`), []byte("\u2028"))
}
