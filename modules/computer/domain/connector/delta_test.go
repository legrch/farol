package connector

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDeltaWritesAClearedFieldAsNullAndOmitsTheRest(t *testing.T) {
	tunnel := "tunnel-1"
	before := Settings{Revision: 4, Connector: Connector{Generation: 2, TunnelID: &tunnel}}
	after := before
	after.Connector.TunnelID = nil
	data, err := json.Marshal(diff(before, after))
	if err != nil || string(data) != `{"connector":{"tunnelId":null}}` {
		t.Fatalf("%s %v", data, err)
	}
	if !diff(before, before).Unchanged() {
		t.Fatal("equal settings changed")
	}
	// Equal values behind different pointers are not a change.
	same := "tunnel-1"
	after.Connector.TunnelID = &same
	if !diff(before, after).Unchanged() {
		t.Fatal("an equal tunnel changed")
	}
}

func TestSameReadsValuesThroughEveryPointer(t *testing.T) {
	folder, again, other, action := "a", "a", "b", "act"
	readiness := func(workspace, needs *string) Readiness {
		return Readiness{Verified: &Verification{WorkspaceID: workspace}, NeedsAction: needs}
	}
	if !sameReadiness(readiness(&folder, &action), readiness(&again, &action)) ||
		sameReadiness(readiness(&folder, &action), readiness(&other, &action)) ||
		sameReadiness(readiness(&folder, &action), readiness(&folder, nil)) ||
		sameReadiness(readiness(&folder, nil), Readiness{}) {
		t.Fatal("readiness is compared by value")
	}
	attachment := func(workspace *string, receipt string) *Attachment {
		return &Attachment{AttachmentProof: AttachmentProof{WorkspaceID: workspace, ReceiptSHA256: receipt}}
	}
	if !sameAttachment(attachment(&folder, "r"), attachment(&again, "r")) ||
		sameAttachment(attachment(&folder, "r"), attachment(&other, "r")) ||
		sameAttachment(attachment(&folder, "r"), attachment(&folder, "s")) ||
		sameAttachment(attachment(nil, "r"), nil) {
		t.Fatal("an attachment is compared by value")
	}
}

// merged is the settings with a delta written, as its consumer writes it: a
// field that is absent stays, null removes the value.
func merged(t *testing.T, settings Settings, delta Delta) Settings {
	t.Helper()
	document := generic(t, settings).(map[string]any)
	for key, value := range generic(t, delta).(map[string]any) {
		if key != "connector" {
			document[key] = value
			continue
		}
		connector := document[key].(map[string]any)
		for field, changed := range value.(map[string]any) {
			connector[field] = changed
		}
	}
	data, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	var result Settings
	decodeExact(t, data, &result)
	return result
}

func TestEveryRemovalIsWritten(t *testing.T) {
	text, yes, no := "value", true, false
	full := Settings{
		Revision: 3,
		Connector: Connector{
			TunnelID: &text, TunnelClient: &TunnelClient{}, ChatGPTApp: &AppSelection{},
			AppVerificationPending: &yes, Runtime: &Runtime{}, Challenge: &Challenge{},
			Attachment: &Attachment{}, LastVerifiedAttachment: &Attachment{},
		},
		Connect: Readiness{Verified: &Verification{}, NeedsAction: &text, Unavailable: &text, Recovery: text},
	}
	unmarked := full
	unmarked.Connector.AppVerificationPending = &no
	for name, removal := range map[string]struct {
		before Settings
		remove func(*Settings)
	}{
		"tunnel":       {full, func(s *Settings) { s.Connector.TunnelID = nil }},
		"client":       {full, func(s *Settings) { s.Connector.TunnelClient = nil }},
		"app":          {full, func(s *Settings) { s.Connector.ChatGPTApp = nil }},
		"true marker":  {full, func(s *Settings) { s.Connector.AppVerificationPending = nil }},
		"false marker": {unmarked, func(s *Settings) { s.Connector.AppVerificationPending = nil }},
		"runtime":      {full, func(s *Settings) { s.Connector.Runtime = nil }},
		"challenge":    {full, func(s *Settings) { s.Connector.Challenge = nil }},
		"attachment":   {full, func(s *Settings) { s.Connector.Attachment = nil }},
		"last proof":   {full, func(s *Settings) { s.Connector.LastVerifiedAttachment = nil }},
		"verified":     {full, func(s *Settings) { s.Connect.Verified = nil }},
		"needs action": {full, func(s *Settings) { s.Connect.NeedsAction = nil }},
		"unavailable":  {full, func(s *Settings) { s.Connect.Unavailable = nil }},
		"recovery":     {full, func(s *Settings) { s.Connect.Recovery = "" }},
	} {
		after := removal.before
		removal.remove(&after)
		delta := diff(removal.before, after)
		if delta.Unchanged() {
			t.Errorf("%s: a removal reads as unchanged", name)
		}
		if got := merged(t, removal.before, delta); !reflect.DeepEqual(got, after) {
			t.Errorf("%s: written back %+v", name, got.Connector)
		}
	}
}
