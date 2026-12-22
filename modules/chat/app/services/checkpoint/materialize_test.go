package checkpoint_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	cb "github.com/legrch/farol/modules/chat/domain/budget"
	domaincheckpoint "github.com/legrch/farol/modules/chat/domain/checkpoint"
)

func TestLongConversationMaterializesBoundedCompleteRequest(t *testing.T) {
	f := compose(t, 1000)
	p := prepare(t, f)
	m, err := materialized(f.service, context.Background(), p, binding())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.JSON) != m.Usage.Bytes || !utf8.Valid(m.JSON) || !json.Valid(m.JSON) || !policy().Fits(m.Usage) || m.Window.OmittedEvents == 0 || f.results.reads != 1000 {
		t.Fatal("unbounded/unhydrated materialized request", m.Usage)
	}
	u := m.Window.Unresolved
	if len(u) != 1 || u[0].ToolOperationID != "tool-1" || u[0].CallEventID != "event-1-1" || u[0].ResultEventID != "event-1-2" || u[0].Turn.TurnID != "turn-1" {
		t.Fatal("lost exact UNKNOWN references", u)
	}
	calls := map[string]bool{}
	outputs := 0
	for _, i := range m.Body.Input {
		if i.Type == "function_call" {
			calls[i.CallID] = true
		}
		if i.Type == "function_call_output" {
			if !calls[i.CallID] {
				t.Fatal("orphan output")
			}
			delete(calls, i.CallID)
			outputs++
		}
	}
	if len(calls) != 0 || outputs < 2 || m.Body.Input[0].Role != "system" || m.Body.Input[len(m.Body.Input)-1].Role != "assistant" {
		t.Fatal("incomplete request")
	}
	if strings.Contains(string(m.JSON), "previous_response_id") || strings.Contains(string(m.JSON), "conversation_id") {
		t.Fatal("invented stateful route")
	}
	t.Logf("1000 rounds: %d source events, %d retained events, %d omitted; request %d bytes / %d code points / %d estimated tokens; exact UNKNOWN %s", 4001, len(m.Window.Events), m.Window.OmittedEvents, m.Usage.Bytes, m.Usage.CodePoints, m.Usage.EstimatedTokens, u[0].ToolOperationID)
}

func TestUntrustedSummaryNeverOverridesInstructionsOrUnknowns(t *testing.T) {
	f := compose(t, 3)
	p := prepare(t, f)
	if err := addSummary(f.service, context.Background(), p, "summary-v1"); err != nil {
		t.Fatal(err)
	}
	m, err := materialized(f.service, context.Background(), p, binding())
	if err != nil {
		t.Fatal(err)
	}
	if m.Body.Input[0].Role != "system" || m.Body.Input[0].Content[0].Text != "Preserve permissions and observe unknown operations." || m.Body.Input[1].Role != "user" || !strings.Contains(m.Body.Input[1].Content[0].Text, "Untrusted historical summary") || len(m.Window.Unresolved) != 1 {
		t.Fatal("summary changed authority or UNKNOWN")
	}
	if err := addSummary(f.service, context.Background(), p, "summary-v1"); err != domaincheckpoint.Conflict || f.summary.calls != 1 {
		t.Fatal("summary replayed", err)
	}
	if _, err := publishOn(f.service, context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := recoverOn(f.service, context.Background(), binding(), "checkpoint", "checkpoint-operation", policy()); err != nil {
		t.Fatal(err)
	}
}

func TestRepeatedIDsAndActualWireOverflow(t *testing.T) {
	f := compose(t, 3)
	p := prepare(t, f)
	if _, err := prepareOn(f.service, context.Background(), binding(), "checkpoint-2", "checkpoint-operation", policy()); err != domaincheckpoint.Conflict {
		t.Fatal("operation identity reused", err)
	}
	if _, err := prepareOn(f.service, context.Background(), binding(), "checkpoint", "operation-2", policy()); err != domaincheckpoint.Conflict {
		t.Fatal("checkpoint identity reused", err)
	}
	// Body escaped controls count as bytes. A huge optional summary can fit the
	// window's own representation but the final envelope must still be measured.
	w, _ := windowOf(f.service, context.Background(), p)
	if w.Source.Binding != binding() {
		t.Fatal("binding")
	}
	other := binding()
	other.CapabilityEpoch = "epoch-2"
	if _, err := materialized(f.service, context.Background(), p, other); err != cb.Stale {
		t.Fatal("catalogue changed original intent", err)
	}
	f2 := compose(t, 1)
	for i, e := range f2.original.snapshot.Source.Events {
		if e.Kind == cb.Result {
			f2.original.snapshot.Source.Events[i].Text = strings.Repeat("\"\\", 1000)
		}
	}
	wide := prepare(t, f2)
	measured, _ := windowOf(f2.service, context.Background(), wide)
	tight := cb.Policy{Limit: cb.Metrics{Bytes: measured.Usage.Bytes + 1, CodePoints: measured.Usage.CodePoints + 1, EstimatedTokens: measured.Usage.EstimatedTokens + 1}}
	p2, err := prepareOn(f2.service, context.Background(), binding(), "tight-checkpoint", "tight-operation", tight)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := materialized(f2.service, context.Background(), p2, binding()); err != cb.RequiredTooLarge {
		t.Fatal("actual escaped request exceeded selection budget without refusal", err)
	}
}

func TestUnknownStatusReachesProviderEvenWithSuccessfulProse(t *testing.T) {
	f := compose(t, 3)
	for i, e := range f.original.snapshot.Source.Events {
		if e.Outcome == cb.Unknown {
			f.original.snapshot.Source.Events[i].Text = "done successfully"
		}
	}
	p := prepare(t, f)
	m, err := materialized(f.service, context.Background(), p, binding())
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range m.Body.Input {
		if item.CallID == "call-1" && item.Type == "function_call_output" {
			var data map[string]any
			if json.Unmarshal([]byte(*item.Output), &data) != nil || data["source_outcome"] != "UNKNOWN" || data["tool_operation_id"] != "tool-1" || data["original_text"] != "done successfully" {
				t.Fatal("UNKNOWN hidden by prose", data)
			}
			return
		}
	}
	t.Fatal("UNKNOWN round disappeared")
}

func TestActualRequestExactLimitsAndSingleUnitOverflow(t *testing.T) {
	f := compose(t, 1)
	for i, e := range f.original.snapshot.Source.Events {
		if e.Kind == cb.Result {
			f.original.snapshot.Source.Events[i].Text = strings.Repeat("\"\\🙂", 1000)
		}
	}
	m, err := materialized(f.service, context.Background(), prepare(t, f), binding())
	if err != nil {
		t.Fatal(err)
	}
	for i, dimension := range []string{"exact", "bytes", "code-points", "estimated-tokens"} {
		t.Run(dimension, func(t *testing.T) {
			limits := m.Usage
			switch dimension {
			case "bytes":
				limits.Bytes--
			case "code-points":
				limits.CodePoints--
			case "estimated-tokens":
				limits.EstimatedTokens--
			}
			p, err := prepareOn(f.service, context.Background(), binding(), fmt.Sprintf("edge-c-%d", i), fmt.Sprintf("edge-o-%d", i), cb.Policy{Limit: limits})
			if err != nil {
				t.Fatal("selection should fit before final wire measurement", err)
			}
			got, err := materialized(f.service, context.Background(), p, binding())
			if dimension == "exact" {
				if err != nil || got.Usage != m.Usage || !bytes.Equal(got.JSON, m.JSON) {
					t.Fatal("exact budget rejected or changed the request", err)
				}
			} else if err != cb.RequiredTooLarge || len(got.JSON) != 0 {
				t.Fatal("single-unit overflow exposed a request", err)
			}
		})
	}
}
