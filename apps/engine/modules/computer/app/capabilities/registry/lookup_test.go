package registry

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/catalogue"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// Only a look into the log that nobody took is asked again, for five seconds.
func TestLooksIntoTheLog(t *testing.T) {
	const look = `{"requestId":"00000000-0000-4000-8000-000000000001","workspaceId":"workspace"}`
	r := recorded(t, object(read(t, golden+"sessions/tools-success.json")))
	tool, input := "", []byte(nil)
	for _, params := range r.calls {
		if s := r.open(t); s.tools[params.Text("name")].Family == catalogue.Diagnostic {
			tool, input = params.Text("name"), arguments(params)
		}
	}
	if tool == "" {
		t.Fatal("no recorded look like", look)
	}
	answered := func(status, code string) exchange {
		return exchange{reply: document.New(pair("status", status), pair("code", code))}
	}
	for name, test := range map[string]struct {
		exchanges []exchange
		again     bool
		asked     int
		lookup    string
	}{
		"never taken":  {[]exchange{answered("unavailable", "handler_backpressure")}, true, 200, "unavailable"},
		"never sent":   {[]exchange{{err: failure.New(failure.Unavailable, "backpressure")}}, true, 200, "unavailable"},
		"taken later":  {[]exchange{answered("unavailable", "capability_unavailable"), answered("unavailable", "other")}, false, 2, "unavailable"},
		"lost":         {[]exchange{{err: failure.New(failure.Unknown, "response_timeout")}}, false, 1, "unavailable"},
		"log not kept": {nil, false, 0, "incomplete"},
	} {
		s := open(t, r.capabilities, test.exchanges)
		s.engine.anything, s.engine.again, s.log.unready = true, test.again, test.lookup == "incomplete"
		raw, err := s.Call(context.Background(), capabilityport.CallParams{
			Name:      tool,
			Arguments: input,
		})
		if err != nil || len(s.engine.asked) != test.asked || !strings.Contains(string(raw), `"lookup":"`+test.lookup+`"`) {
			t.Errorf("%s: asked %d times, %s %v", name, len(s.engine.asked), raw, err)
		}
	}
}
