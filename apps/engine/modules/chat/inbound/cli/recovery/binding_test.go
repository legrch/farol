package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// Only wire correlation is exercised here. Complete zero structs do not grant
// domain validity or native eligibility; the service's inspections still do.
func bindingFixture(t *testing.T) (store.PreservedRecoveryInput, []byte) {
	t.Helper()
	var selected store.PreservedRecoveryInput
	if err := json.Unmarshal([]byte(`{"Mutations":[{"Binding":{"Identity":{"OperationID":"operation","OwnerID":"owner","Scope":"owner-settings","ProfileID":"profile","ComputerID":"computer"},"WorkspaceID":"workspace","RequestDigest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","ComputerGeneration":1,"RelativePath":"note.md"}}]}`), &selected); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(selected)
	if err != nil {
		t.Fatal(err)
	}
	return selected, raw
}

func TestBindingsMatchTheHostsWireRepresentation(t *testing.T) {
	selected, canonical := bindingFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if !bindingsMatch(ctx, canonical, selected) {
		t.Fatal("complete native binding refused")
	}
	var frame map[string]any
	decoder := json.NewDecoder(bytes.NewReader(canonical))
	decoder.UseNumber()
	if err := decoder.Decode(&frame); err != nil {
		t.Fatal(err)
	}
	binding := frame["Mutations"].([]any)[0].(map[string]any)["Binding"].(map[string]any)
	identity := binding["Identity"].(map[string]any)
	for _, key := range []string{"SessionID", "TaskID", "TaskEpoch", "ParticipantID"} {
		delete(identity, key)
	}
	omitted, err := json.Marshal(frame)
	if err != nil || !bindingsMatch(ctx, omitted, selected) {
		t.Fatal("existing four omitted Identity zeros refused", err)
	}
	for _, field := range []string{"Identity", "Connector", "ComputerGeneration", "WorkspaceID", "RequestDigest", "RelativePath"} {
		var value map[string]any
		if json.Unmarshal(canonical, &value) != nil {
			t.Fatal("fixture JSON")
		}
		delete(value["Mutations"].([]any)[0].(map[string]any)["Binding"].(map[string]any), field)
		raw, err := json.Marshal(value)
		if err != nil || bindingsMatch(ctx, raw, selected) {
			t.Fatal("omitted native binding field admitted", field, err)
		}
	}
	for _, value := range []any{nil, map[string]any{}, map[string]any{"SessionID": ""}} {
		binding["Connector"] = value
		raw, err := json.Marshal(frame)
		if err != nil || bindingsMatch(ctx, raw, selected) {
			t.Fatal("noncanonical Connector admitted", err)
		}
	}
	// An explicit null is not one of the four omitted defaults.
	identity["SessionID"] = nil
	var original map[string]any
	if json.Unmarshal(canonical, &original) != nil {
		t.Fatal("fixture JSON")
	}
	binding["Connector"] = original["Mutations"].([]any)[0].(map[string]any)["Binding"].(map[string]any)["Connector"]
	raw, err := json.Marshal(frame)
	if err != nil || bindingsMatch(ctx, raw, selected) {
		t.Fatal("explicit noncanonical value admitted", err)
	}
}

func TestBindingsMatchKeepExactNumbersCountAndBudget(t *testing.T) {
	selected, _ := bindingFixture(t)
	selected.Mutations[0].Binding.Connector.Generation = 9007199254740993
	raw, err := json.Marshal(selected)
	if err != nil || !bindingsMatch(context.Background(), raw, selected) {
		t.Fatal("exact wire integer lost", err)
	}
	changed := bytes.Replace(raw, []byte("9007199254740993"), []byte("9007199254740992"), 1)
	if bytes.Equal(raw, changed) || bindingsMatch(context.Background(), changed, selected) {
		t.Fatal("adjacent integer collapsed through float precision")
	}
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if bindingsMatch(nil, raw, selected) || bindingsMatch(expired, raw, selected) {
		t.Fatal("missing or expired context admitted")
	}
	// The frame and the selection carry the same number of mutations.
	if bindingsMatch(context.Background(), []byte(`{"Mutations":[]}`), selected) || bindingsMatch(context.Background(), []byte(`not json`), selected) {
		t.Fatal("another mutation count admitted")
	}
	many := store.PreservedRecoveryInput{Mutations: make([]recovery.ComputerOwnerRecord, 129)}
	frame := `{"Mutations":[` + strings.TrimSuffix(strings.Repeat(`{"Binding":{}},`, 129), ",") + `]}`
	if bindingsMatch(context.Background(), []byte(frame), many) {
		t.Fatal("129 mutations admitted")
	}
}
