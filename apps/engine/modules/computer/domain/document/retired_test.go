package document

import (
	"strings"
	"testing"
)

// older is a document an older build saved: a ready runtime of connector
// generation 2 with the given fields of the check by a one-time challenge.
func older(t *testing.T, change func(*Object) *Object) *Object {
	t.Helper()
	value, err := Decode([]byte(strings.NewReplacer("#D", strings.Repeat("d", 64), "#T", "2026-12-20T10:00:00.000Z").Replace(`{
		"connectors":{"generation":2,"tunnelId":"tunnel_fixture","credential":"stored",
			"tunnelClient":{"executablePath":"/opt/tunnel","executableSha256":"#D","version":"1.4.0","protocol":"openai-tunnel-client/v1","verifiedAt":"#T"},
			"runtime":{"state":"ready","connectorGeneration":2,"runtimeGeneration":"#D","computerGeneration":1,"buildId":"#D","observedAt":"#T"},
			"challenge":{"value":"00000000-0000-4000-8000-000000000008","challengeSha256":"#D","runtimeGeneration":"#D","computerGeneration":1,"buildId":"#D","preparedAt":"#T"}},
		"attachment":{"tunnelId":"tunnel_fixture","workspaceId":null,"connectorGeneration":2,"runtimeGeneration":"#D",
			"computerGeneration":1,"buildId":"#D","challengeSha256":"#D","receiptSha256":"#D","verifiedAt":"#T"}}`)))
	if err != nil {
		t.Fatal(err)
	}
	old, _ := value.(*Object)
	first, err := Default("00000000-0000-4000-8000-000000000001")
	if err != nil {
		t.Fatal(err)
	}
	connector := first.At("connectors.secureMcp").Without("confirmed").
		With("appVerificationPending", false).With("attachment", nil).With("lastVerifiedAttachment", nil)
	for _, name := range []string{"generation", "tunnelId", "credential", "tunnelClient", "runtime", "challenge"} {
		connector = connector.With(name, old.Get("connectors."+name))
	}
	d := first.With("connectors.secureMcp", connector)
	d = change(d.With("setup.connect.verified", nil))
	for _, name := range []string{"attachment", "lastVerifiedAttachment"} {
		if d.Text("connectors.secureMcp."+name) == "proof" {
			d = d.With("connectors.secureMcp."+name, old.Get("attachment"))
		}
	}
	return d
}

func TestParseReadsWhatTheChallengeCheckSaved(t *testing.T) {
	const attach = "Attach this connector in ChatGPT, run the one-time challenge, then check its receipt."
	for name, row := range map[string]struct {
		change             func(*Object) *Object
		confirmed, unknown bool
		action             any
	}{
		"a pending check": {func(d *Object) *Object {
			return d.With("connectors.secureMcp.appVerificationPending", true).
				With("setup.connect.outcomeUnknown", true).With("setup.connect.needsAction", legacyPendingApp)
		}, false, false, "Test the app in ChatGPT."},
		"a pending send without the mark": {func(d *Object) *Object {
			return d.With("setup.connect.outcomeUnknown", true).With("setup.connect.needsAction", legacyPendingApp)
		}, false, false, "Test the app in ChatGPT."},
		"a proof of this generation": {func(d *Object) *Object {
			return d.With("connectors.secureMcp.attachment", "proof").With("setup.connect.needsAction", attach)
		}, true, false, nil},
		"the last proof of this generation": {func(d *Object) *Object {
			return d.With("connectors.secureMcp.lastVerifiedAttachment", "proof")
		}, true, false, "Add a read-only workspace."},
		"a proof of an earlier generation": {func(d *Object) *Object {
			return d.With("connectors.secureMcp.lastVerifiedAttachment", "proof").
				With("connectors.secureMcp.generation", uint64(3)).With("connectors.secureMcp.runtime", nil).
				With("setup.connect.needsAction", attach)
		}, false, false, "Test the app in ChatGPT."},
		"an unknown outcome of another cause": {func(d *Object) *Object {
			return d.With("setup.connect.outcomeUnknown", true).With("setup.connect.needsAction", "Check.")
		}, false, true, "Check."},
		"an unknown process under a pending check": {func(d *Object) *Object {
			return d.With("connectors.secureMcp.appVerificationPending", true).
				With("connectors.secureMcp.runtime.state", "outcome_unknown").
				With("setup.connect.outcomeUnknown", true).With("setup.connect.needsAction", "Check.")
		}, false, true, "Check."},
	} {
		saved := older(t, row.change)
		if name == "the last proof of this generation" {
			saved = saved.With("setup.connect.needsAction", "Add a read-only workspace.")
		}
		read, err := Parse(saved)
		if err != nil {
			t.Fatal(name, err)
		}
		confirmed := read.At("connectors.secureMcp.confirmed")
		if (confirmed != nil) != row.confirmed || row.confirmed &&
			(confirmed.Text("tunnelId") != "tunnel_fixture" || confirmed.Count("connectorGeneration") != 2 ||
				confirmed.Text("confirmedAt") != "2026-12-20T10:00:00.000Z") {
			t.Errorf("%s: %s", name, Compact(read.At("connectors")))
		}
		if read.Flag("setup.connect.outcomeUnknown") != row.unknown || read.Get("setup.connect.needsAction") != row.action {
			t.Errorf("%s: %s", name, Compact(read.At("setup.connect")))
		}
		written := string(File(read))
		for _, field := range []string{`"challenge"`, `"attachment"`, `"lastVerifiedAttachment"`, `"appVerificationPending"`} {
			if strings.Contains(written, field) {
				t.Errorf("%s writes %s", name, field)
			}
		}
	}
}

func TestParseDropsMismatchedConfirmationBeforeMigration(t *testing.T) {
	const key = "connectors.secureMcp."
	saved := older(t, func(d *Object) *Object { return d.With(key+"attachment", "proof") })
	for _, proof := range []*Object{
		New(Pair{"tunnelId", "tunnel_fixture"}, Pair{"connectorGeneration", 1.0}),
		New(Pair{"tunnelId", "tunnel_fixture"}, Pair{"connectorGeneration", 3.0}),
		New(Pair{"tunnelId", "tunnel_other"}, Pair{"connectorGeneration", 2.0}),
	} {
		stale := saved.With(key+"confirmed", proof.With("confirmedAt", "2026-12-21T10:00:00.000Z"))
		read, err := Parse(stale.With(key+"attachment", nil))
		if err != nil {
			t.Fatal(err)
		}
		if read.At("connectors.secureMcp.confirmed") != nil {
			t.Error("kept", string(Compact(proof)))
		}
		read, err = Parse(stale)
		if err != nil || read.Text("connectors.secureMcp.confirmed.confirmedAt") != "2026-12-20T10:00:00.000Z" {
			t.Error("valid legacy proof lost", err)
		}
	}
}
