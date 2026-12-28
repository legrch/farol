package probe

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
)

type task struct {
	asked  contract.Request
	answer *contract.Response
	fails  error
}

func (c *task) Check(_ context.Context, in contract.Request) (*contract.Response, error) {
	c.asked = in
	return c.answer, c.fails
}

var chosen = settings.Codex{ExecutablePath: "/c", ExecutableSHA256: "x"}

func TestTaskChecksTheChosenFile(t *testing.T) {
	said := &task{answer: &contract.Response{Refused: &contract.Refusal{Proof: "message", Code: "LACKING"},
		Found: &contract.Found{ExecutablePath: "/c", ExecutableSHA256: "x", Version: "1", Protocol: "p", SchemaSHA256: "s", MessageLacking: true,
			Interrupt: &contract.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "i"}}}}
	found, refused, err := Codex{Task: said}.Check(t.Context(), chosen)
	want := settings.Checked{Codex: chosen, Version: "1", Protocol: "p", SchemaSHA256: "s", Controls: settings.Controls{ExecutableSHA256: "x", MessageLacking: true,
		Interrupt: &settings.Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "i"}}}
	if err != nil || !reflect.DeepEqual(found, want) || refused == nil || *refused != (settings.SchemaRefusal{Proof: "message", Code: "LACKING"}) ||
		said.asked != (contract.Request{ExecutablePath: "/c", ExecutableSHA256: "x"}) {
		t.Fatalf("%+v %+v %v, asked %+v", found, refused, err, said.asked)
	}
	said.answer.Refused = nil
	said.answer.Found.Message = &contract.Control{Kind: "m"}
	if found, refused, err := (Codex{Task: said}).Check(t.Context(), chosen); err != nil || refused != nil || found.Controls.Message == nil || found.Controls.Message.Kind != "m" {
		t.Fatal(found, refused, err)
	}
}

func TestACheckThatFoundNothingIsAnErrorBesideItsRefusal(t *testing.T) {
	base := &contract.Refusal{Proof: "base", Code: "LACKING"}
	for name, said := range map[string]*task{
		"refused": {answer: &contract.Response{Refused: base}}, "failed": {fails: errors.New("/a/path")}, "nothing": {},
	} {
		found, refused, err := Codex{Task: said}.Check(t.Context(), chosen)
		if err == nil || strings.Contains(err.Error(), "/") || !reflect.DeepEqual(found, settings.Checked{}) || (refused != nil) != (name == "refused") {
			t.Error(name, found, refused, err)
		}
	}
}
