package request

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// widen spells the facts of a connector row as the table reads them.
func widen(row map[string]any) map[string]any {
	computer := row["computer"].(map[string]any)
	return map[string]any{
		"revision":  row["revision"],
		"computer":  map[string]any{"generation": computer["generation"], "workspaces": computer["workspaces"]},
		"step":      map[string]any{"verified": computer["verified"]},
		"connector": row["connector"],
		"connect":   row["connect"],
	}
}

// The desktop rows through the table's own decoding and spelling. The rows
// where Go answers otherwise on purpose are replayed by the domain.
func TestConnectorRowsThroughTheTable(t *testing.T) {
	var table struct {
		Cases []struct {
			Name     string         `json:"name"`
			Op       string         `json:"op"`
			Settings map[string]any `json:"settings"`
			Input    map[string]any `json:"input"`
			Answer   map[string]any `json:"answer"`
			Differs  string         `json:"difference"`
		} `json:"cases"`
	}
	read(t, "connector-record-cases.json", &table)
	ran := map[string]bool{}
	for _, row := range table.Cases {
		// These are steps of the other rules, which the domain replays; the
		// desktop asks for none of them.
		if row.Differs != "" || slices.Contains([]string{"apply", "invalidate", "retain"}, row.Op) {
			continue
		}
		ran[row.Op] = true
		delta, err := apply(t, widen(row.Settings), row.Op, row.Input)
		answer := any(map[string]any{"delta": delta})
		var refusal domain.ConnectorRefusal
		if errors.As(err, &refusal) {
			answer = map[string]any{"refusal": string(refusal)}
		} else if err != nil {
			t.Error(row.Name, err)
			continue
		}
		if !reflect.DeepEqual(answer, any(row.Answer)) {
			t.Errorf("%s\n got %v\nwant %v", row.Name, answer, row.Answer)
		}
	}
	for kind := range records {
		if !ran[kind] {
			t.Error("no row through", kind)
		}
		if _, err := run(facts{}, change{
			Kind:  kind,
			Input: []byte(`{"more":1}`),
		}); !errors.Is(err, domain.ErrPolicyInput) {
			t.Error(kind, err)
		}
	}
}

// Each row is one input of a rule and the rule call it reads as, none where the
// input is refused.
func TestTheInputsOfTheConnectorRules(t *testing.T) {
	const now = "2026-12-23T10:00:00.000Z"
	tunnelID := "tunnel"
	state := connector.Settings{
		Revision: 5,
		Computer: connector.Computer{Generation: 4},
		Connector: connector.Connector{
			Generation: 3,
			TunnelID:   &tunnelID,
			TunnelClient: &connector.TunnelClient{
				ClientSelection: connector.ClientSelection{ExecutablePath: "/old"},
			},
			Credential: connector.CredentialStored,
		},
	}
	fenced := state
	fenced.Connect.OutcomeUnknown = true
	type answer func() (connector.Delta, error)
	client := func(c connector.ClientSelection) answer {
		return func() (connector.Delta, error) { return connector.SelectClient(state, c, now) }
	}
	full := connector.ClientSelection{
		ExecutablePath:   "/c",
		ExecutableSHA256: "sha",
		Version:          "v",
		Protocol:         "p",
	}
	app := func(a connector.AppSelection) answer {
		return func() (connector.Delta, error) { return connector.SelectApp(state, a) }
	}
	chosen := connector.AppSelection{
		Name:                "app",
		TunnelID:            "tunnel",
		ConnectorGeneration: 3,
	}
	observe := func(o connector.RuntimeObservation) answer {
		return func() (connector.Delta, error) { return connector.ObserveRuntime(state, o, now) }
	}
	seen := connector.RuntimeObservation{
		State:              connector.RuntimeReady,
		RuntimeGeneration:  "r",
		ComputerGeneration: 4,
		BuildID:            "b",
	}
	selectTunnel := func(id string) answer {
		return func() (connector.Delta, error) { return connector.SelectTunnel(state, id) }
	}
	keep := func(c connector.Credential) answer {
		return func() (connector.Delta, error) { return connector.RecordCredential(state, c) }
	}
	begin := answer(func() (connector.Delta, error) { return connector.BeginCredential(state) })
	revision := uint64(5)
	complete := func(id string, generation uint64, revision *uint64) answer {
		return func() (connector.Delta, error) { return connector.CompleteCredential(fenced, id, generation, revision) }
	}
	release := func(generation, revision uint64) answer {
		return func() (connector.Delta, error) { return connector.ReleaseCredential(fenced, generation, revision) }
	}
	stop := func(s connector.Stop) answer {
		return func() (connector.Delta, error) { return connector.PublishStop(state, s, now) }
	}
	const fullClient = `{"executablePath":"/c","executableSha256":"sha","version":"v","protocol":"p"}`
	const fullApp = `{"name":"app","tunnelId":"tunnel","connectorGeneration":3}`
	const fullSeen = `{"state":"ready","runtimeGeneration":"r","computerGeneration":4,"buildId":"b"}`
	for _, row := range []struct {
		kind  string
		input string
		want  answer
	}{
		{"selectClient", fullClient, client(full)},
		{"selectClient", `{"ExecutablePath":"/c","executableSHA256":"sha","VERSION":"v","protocol":"p"}`, client(full)},
		{"selectClient", `{"executablePath":"/x","executablePath":"/c","executableSha256":"sha","version":"v","protocol":"p"}`, client(full)},
		{"selectClient", `{}`, client(connector.ClientSelection{})},
		{"selectClient", `null`, client(connector.ClientSelection{})},
		{"selectClient", `{"version":null}`, client(connector.ClientSelection{})},
		{"selectClient", `{} more`, client(connector.ClientSelection{})},
		{"selectClient", `{"verifiedAt":"t"}`, nil},
		{"selectClient", `{"ClientSelection":{}}`, nil},
		{"selectClient", `{"version":1}`, nil},
		{"selectClient", `[]`, nil},
		{"selectClient", ``, nil},
		{"selectClient", `{"version":"\ud800"}`, nil},
		{"selectTunnel", `{"tunnelId":"next"}`, selectTunnel("next")},
		{"selectTunnel", `{"TunnelID":"next","generation":1,"revision":2}`, selectTunnel("next")},
		{"selectTunnel", `{}`, selectTunnel("")},
		{"selectTunnel", `null`, selectTunnel("")},
		{"selectTunnel", `{"tunnelId":"next","more":1}`, nil},
		{"selectTunnel", `{"tunnelId":1}`, nil},
		{"recordCredential", `{"credential":"missing"}`, keep(connector.CredentialMissing)},
		{"recordCredential", `{"Credential":"missing"}`, keep(connector.CredentialMissing)},
		{"recordCredential", `{}`, keep("")},
		{"recordCredential", `null`, keep("")},
		{"recordCredential", `{"credential":"missing","more":1}`, nil},
		{"recordCredential", `{"credential":1}`, nil},
		{"beginCredential", `{}`, begin},
		{"beginCredential", `null`, begin},
		{"beginCredential", `{"more":1}`, nil},
		{"beginCredential", `[]`, nil},
		{"completeCredential", `{"tunnelId":"next","generation":3,"revision":5}`, complete("next", 3, &revision)},
		{"completeCredential", `{"tunnelId":"next","generation":3,"revision":null}`, complete("next", 3, nil)},
		{"completeCredential", `{"tunnelId":"next","generation":3}`, complete("next", 3, nil)},
		{"completeCredential", `null`, complete("", 0, nil)},
		{"completeCredential", `{"more":1}`, nil},
		{"completeCredential", `{"generation":-1}`, nil},
		{"releaseCredential", `{"generation":3,"revision":5}`, release(3, 5)},
		{"releaseCredential", `{"GENERATION":3,"revision":5}`, release(3, 5)},
		{"releaseCredential", `{}`, release(0, 0)},
		{"releaseCredential", `null`, release(0, 0)},
		{"releaseCredential", `{"tunnelId":"next","generation":3,"revision":5}`, nil},
		{"releaseCredential", `{"generation":"3"}`, nil},
		{"selectApp", fullApp, app(chosen)},
		{"selectApp", `{"Name":"app","tunnelID":"tunnel","connectorGeneration":3}`, app(chosen)},
		{"selectApp", `{}`, app(connector.AppSelection{})},
		{"selectApp", `null`, app(connector.AppSelection{})},
		{"selectApp", `{"name":"app","more":1}`, nil},
		{"selectApp", `{"connectorGeneration":"3"}`, nil},
		{"observeRuntime", fullSeen, observe(seen)},
		{"observeRuntime", `{"State":"ready","runtimeGeneration":"r","computerGeneration":4,"buildID":"b"}`, observe(seen)},
		{"observeRuntime", `{}`, observe(connector.RuntimeObservation{})},
		{"observeRuntime", `null`, observe(connector.RuntimeObservation{})},
		{"observeRuntime", `{"state":"ready","connectorGeneration":3}`, nil},
		{"observeRuntime", `{"observedAt":"o"}`, nil},
		{"observeRuntime", `{"RuntimeObservation":{}}`, nil},
		{"observeRuntime", `{"state":1}`, nil},
		{"publishStop", `{"purpose":"x","revision":5}`, stop(connector.Stop{
			Purpose:  "x",
			Revision: &revision,
		})},
		{"publishStop", `{}`, stop(connector.Stop{})},
		{"publishStop", `null`, stop(connector.Stop{})},
		{"publishStop", `{"more":1}`, nil},
	} {
		held := state
		if row.kind == "completeCredential" || row.kind == "releaseCredential" {
			held = fenced
		}
		delta, err := records[row.kind](held, change{
			Kind:  row.kind,
			Now:   now,
			Input: []byte(row.input),
		})
		want, refusal := connector.Delta{}, error(domain.ErrPolicyInput)
		if row.want != nil {
			want, refusal = row.want()
		}
		if !errors.Is(err, refusal) || !reflect.DeepEqual(delta, want) {
			t.Errorf("%s %s: %+v %v, want %+v %v", row.kind, row.input, delta, err, want, refusal)
		}
	}
}
