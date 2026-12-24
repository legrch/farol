package codex

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"testing"

	task "github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

func TestSourceOnlyConnectionEpochChangeFencesBeforeMutation(t *testing.T) {
	c, f := newFixture(t)
	f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
		if q.method == "model/list" {
			raw, _ := json.Marshal(map[string]any{"method": "account/updated", "params": map[string]any{}})
			return fixtureSend(conn, 1, raw)
		}
		return nil
	}
	r, _ := c.Create(context.Background(), dispatch(c.selection, "changed-epoch"), func(task.Reference) error { t.Fatal("epoch change published lineage"); return nil })
	if r.State != task.Rejected || len(f.seen("thread/start")) != 0 {
		t.Fatal("changed epoch allowed effect")
	}
}
func TestSourceOnlySharedConsentIsUnanswered(t *testing.T) {
	for _, method := range []string{"item/commandExecution/requestApproval", "item/fileChange/requestApproval", "item/permissions/requestApproval", "item/tool/requestUserInput", "mcpServer/elicitation/request", "execCommandApproval", "applyPatchApproval"} {
		t.Run(method, func(t *testing.T) {
			c, f := newFixture(t)
			f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
				if q.method == "model/list" {
					raw, _ := json.Marshal(map[string]any{"id": "unowned-consent", "method": method, "params": map[string]any{}})
					return fixtureSend(conn, 1, raw)
				}
				return nil
			}
			// The peer accepts only actual client method requests, so an error/answer
			// to consent would close it before the project catalogue can complete.
			if caps, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !caps.Create {
				t.Fatalf("consent answered or blocked reader: %+v %v", caps, err)
			}
		})
	}
}
func TestSourceOnlyUnownedServerRequestGetsNoApproval(t *testing.T) {
	c, f := newFixture(t)
	answered := false
	f.beforeReply = func(q fixtureRequest, conn net.Conn, r *bufio.Reader) error {
		if q.method != "model/list" {
			return nil
		}
		raw, _ := json.Marshal(map[string]any{"id": "unowned-tool", "method": "item/tool/call", "params": map[string]any{}})
		if err := fixtureSend(conn, 1, raw); err != nil {
			return err
		}
		_, reply, err := fixtureRead(r)
		if err != nil {
			return err
		}
		m, err := parse(reply)
		if err != nil {
			return err
		}
		e, ok := object(m, "error")
		answered = equals(m, "id", "unowned-tool") && ok && string(e["code"]) == "-32601"
		return nil
	}
	if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !answered {
		t.Fatal("unsupported request response missing or not exact")
	}
}
func TestSourceOnlyPingUsesMaskedPong(t *testing.T) {
	c, f := newFixture(t)
	pong := false
	f.beforeReply = func(q fixtureRequest, conn net.Conn, r *bufio.Reader) error {
		if q.method != "model/list" {
			return nil
		}
		if err := fixtureSend(conn, 9, []byte("fixture-ping")); err != nil {
			return err
		}
		op, raw, err := fixtureRead(r)
		pong = op == 10 && string(raw) == "fixture-ping"
		return err
	}
	if _, err := c.Supports(context.Background(), c.selection.Binding); err != nil || !pong {
		t.Fatal("ping handling failed")
	}
}

func TestMethodAllowlistAndMutationClassification(t *testing.T) {
	for _, m := range []string{"initialize", "model/list", "project/list", "thread/start", "turn/start", "turn/steer", "turn/interrupt", "thread/read", "thread/turns/list", "thread/items/list"} {
		if !allowed(m) {
			t.Fatalf("%s refused", m)
		}
	}
	for _, m := range []string{"", "thread/delete", "account/read", "turn/cancel"} {
		if allowed(m) {
			t.Fatalf("%s allowed", m)
		}
	}
	for _, m := range []string{"thread/start", "turn/start", "turn/steer", "turn/interrupt"} {
		if !mutationMethod(m) {
			t.Fatalf("%s is a mutation", m)
		}
	}
	for _, m := range []string{"thread/read", "initialize", "model/list"} {
		if mutationMethod(m) {
			t.Fatalf("%s is not a mutation", m)
		}
	}
}

func TestConsentMethodsAndRPCIdentifiers(t *testing.T) {
	if !consent("applyPatchApproval") || consent("item/tool/call") || consent("") {
		t.Fatal("consent classification")
	}
	for _, id := range []string{`"abc"`, `7`, `-9007199254740991`} {
		if !rpcID(json.RawMessage(id)) {
			t.Fatalf("%s refused", id)
		}
	}
	for _, id := range []string{`9007199254740992`, `1.5`, `null`, `{}`, `""`, `"a b"`} {
		if rpcID(json.RawMessage(id)) {
			t.Fatalf("%s accepted", id)
		}
	}
}
