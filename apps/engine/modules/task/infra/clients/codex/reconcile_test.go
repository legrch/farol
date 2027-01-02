package codex

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
)

// newLookupFixture is a client qualified to look for a lost turn, after a known
// one or in a thread that had none.
func newLookupFixture(t *testing.T) (*Client, *pipeFixture) {
	t.Helper()
	c, f := newFollowupFixture(t)
	c.message = messageQualification(c.selection)
	return c, f
}

func userMessage(clientID any, text string) map[string]any {
	return map[string]any{
		"id":       "item-user",
		"type":     "userMessage",
		"clientId": clientID,
		"content": []any{map[string]any{
			"type":          "text",
			"text":          text,
			"text_elements": []any{},
		}},
	}
}

// openedWith lists the items of the asked turn.
func openedWith(q fixtureRequest, items ...map[string]any) any {
	turnID, _ := fields.Text(q.params, "turnId")
	rows := []any{}
	for _, item := range items {
		rows = append(rows, map[string]any{
			"turnId": turnID,
			"item":   item,
		})
	}
	return map[string]any{
		"data":       rows,
		"nextCursor": nil,
	}
}

// A steer of a handed off task is named as its start is, and only where the ID
// is proven to come back. A delegation's steer is sent as ever.
func TestSourceOnlyOnlyAProvenHandedOffSteerNamesItsMessage(t *testing.T) {
	const steer = `{%s"expectedTurnId":"turn-exact","input":[{"text":"source-only bounded request","type":"text"}],"threadId":"thread-exact"}`
	for _, handed := range []bool{false, true} {
		for _, proven := range []bool{false, true} {
			c, f := newMessageFixture(t)
			if proven {
				c.message = messageQualification(c.selection)
			}
			d := messageDispatch(c.selection, "op-steer")
			named := ""
			if handed {
				d.Intent.Parent = task.Parent{}
				if proven {
					named = `"clientUserMessageId":"op-steer",`
				}
			}
			r, err := c.Dispatch(context.Background(), d, func(task.Reference) error { return nil })
			if err != nil || r.State != task.Known || len(f.seen("turn/steer")) != 1 {
				t.Fatal(handed, proven, r, err)
			}
			raw, err := json.Marshal(f.seen("turn/steer")[0].params)
			if err != nil || string(raw) != fmt.Sprintf(steer, named) {
				t.Fatal(handed, proven, string(raw), err)
			}
		}
	}
}

func messageQualification(s selectionclient.Selection) selectionclient.MessageQualification {
	return selectionclient.MessageQualification{
		Selection: s,
		Witness: selectionclient.MessageSchemaWitness{
			Kind:             selectionclient.MessageSchemaKind,
			Protocol:         s.Protocol,
			BaseSchemaSHA256: s.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("9", 64),
		},
	}
}

// Only the start of a handed off task names its message, and only it needs the
// proof that the ID comes back. Without that proof a Chat delegation is sent as
// ever and a handed off task is sent nothing. What a delegation sends is pinned
// byte for byte, with the proof and without it.
func TestSourceOnlyOnlyHandedOffStartsNeedAndNameTheirMessage(t *testing.T) {
	const (
		thread = `{"allowProviderModelFallback":false,"approvalPolicy":"never","cwd":"/fixture/writer","ephemeral":false,"model":"fixture-model","projectId":"saved-project","sandbox":"workspace-write"}`
		turn   = `{"approvalPolicy":"never",%s"cwd":"/fixture/writer","effort":"high","input":[{"text":"source-only bounded request","type":"text"}],"model":"fixture-model","sandboxPolicy":{"excludeSlashTmp":true,"excludeTmpdirEnvVar":true,"networkAccess":false,"type":"workspaceWrite","writableRoots":["/fixture/writer"]},"threadId":"thread-exact"}`
	)
	sent := func(t *testing.T, f *pipeFixture, method string) string {
		t.Helper()
		requests := f.seen(method)
		if len(requests) != 1 {
			t.Fatal(method, len(requests))
		}
		raw, err := json.Marshal(requests[0].params)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	for _, handed := range []bool{false, true} {
		for _, proven := range []bool{false, true} {
			for _, action := range []task.Action{task.Create, task.Continue} {
				t.Run(fmt.Sprintf("%s handed %t proven %t", action, handed, proven), func(t *testing.T) {
					c, f := newFixture(t)
					d := dispatch(c.selection, "op-send")
					if action == task.Continue {
						c, f = newFollowupFixture(t)
						d = followupDispatch(c.selection, "op-send")
					}
					if proven {
						c.message = messageQualification(c.selection)
					}
					named := ""
					if handed {
						d.Intent.Parent = task.Parent{}
						d.Intent.Admission = task.AdmissionBinding{
							OwnerID:       "owner",
							SessionID:     "session",
							TaskID:        d.Intent.TaskID,
							TaskEpoch:     2,
							ParticipantID: "participant",
							TurnID:        "farol-turn",
						}
						named = `"clientUserMessageId":"op-send",`
					}
					r, err := c.Dispatch(context.Background(), d, func(task.Reference) error { return nil })
					if handed && !proven {
						if err != nil || r.State != task.Rejected || r.Code != "TASK_CONTROL_NOT_QUALIFIED" || len(f.requests) != 0 {
							t.Fatal(r, err, len(f.requests))
						}
						return
					}
					if err != nil || r.State != task.Known {
						t.Fatal(r, err)
					}
					if got, want := sent(t, f, "turn/start"), fmt.Sprintf(turn, named); got != want {
						t.Fatal(got)
					}
					if action == task.Create {
						if got := sent(t, f, "thread/start"); got != thread {
							t.Fatal(got)
						}
					}
				})
			}
		}
	}
}

func TestSourceOnlyMessageQualificationBindsWholeSelection(t *testing.T) {
	s := testSelection()
	options := func(q selectionclient.MessageQualification) Options {
		return Options{
			Selection: s,
			Message:   q,
			Boundary:  &pipeFixture{selection: s},
			Now:       time.Now,
			Recheck:   func(context.Context, task.Binding) error { return nil },
		}
	}
	if _, err := New(options(messageQualification(s))); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*selectionclient.MessageQualification){
		"selection": func(q *selectionclient.MessageQualification) {
			q.Selection.ExpiresAt = q.Selection.ExpiresAt.Add(time.Second)
		},
		"kind":        func(q *selectionclient.MessageQualification) { q.Witness.Kind = selectionclient.FollowupSchemaKind },
		"baseline":    func(q *selectionclient.MessageQualification) { q.Witness.BaseSchemaSHA256 = strings.Repeat("e", 64) },
		"same-digest": func(q *selectionclient.MessageQualification) { q.Witness.SchemaSHA256 = q.Witness.BaseSchemaSHA256 },
	} {
		t.Run(name, func(t *testing.T) {
			q := messageQualification(s)
			change(&q)
			if c, err := New(options(q)); c != nil || !errors.Is(err, domain.ErrInvalid) {
				t.Fatal("unbound message grant accepted", err)
			}
		})
	}
}
