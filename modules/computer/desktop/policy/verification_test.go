package policy

import (
	"context"
	"errors"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/computer/app/services/settings"
)

// What a recorded host says of the further controls travels with the
// publications of a launch that may control tasks, and of no other.
func TestMeasuredControlsTravelBesideTheSavedFacts(t *testing.T) {
	digest, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	recorded := func(controls string) Asked {
		return Asked{Kind: "codexHost", Input: []byte(`{"executablePath":"/bin/codex","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `"` + controls + `}`)}
	}
	message := `,"taskControls":{"message":{"kind":"codex-message-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"` + digest + `","schemaSha256":"` + other + `"}}`

	var absent *Measured
	absent.Enable(true)
	absent.read(recorded(message))
	if absent.behind() || absent.publishing() != nil {
		t.Fatal("an absent owner held something")
	}

	off := new(Measured)
	off.read(recorded(message))
	if off.behind() || off.publishing() != nil {
		t.Fatal("a launch without control published a proof")
	}

	m := new(Measured)
	m.Enable(true)
	if m.behind() || m.publishing() != nil {
		t.Fatal("something was invented")
	}
	m.read(recorded(message))
	if !m.behind() {
		t.Fatal("a new proof is not owed to a publication")
	}
	got := m.publishing()
	if got == nil || got.ExecutableSha256 != digest || got.Message == nil || got.Message.SchemaSha256 != other || got.Interrupt != nil || m.behind() {
		t.Fatalf("published %+v", got)
	}
	// The same measurement again, and an input that says nothing, owe nothing.
	m.read(recorded(message))
	m.read(recorded(""))
	m.read(Asked{Kind: "codexHostFailure", Input: []byte(`{"failure":"unreachable"}`)})
	if m.behind() {
		t.Fatal("nothing moved")
	}
	// A check that proves nothing withdraws what an earlier one proved, and still
	// says that this Codex was asked.
	m.read(recorded(`,"taskControls":{}`))
	if !m.behind() {
		t.Fatal("a withdrawn proof is not owed to a publication")
	}
	if got := m.publishing(); got == nil || got.ExecutableSha256 != digest || got.Message != nil || got.Interrupt != nil || m.behind() {
		t.Fatalf("a withdrawn proof stayed published %+v", got)
	}
}

// writing answers a host record as told, and says whether the publication of the
// record would have carried the measurement.
type writing struct {
	owner
	measured *Measured
	carried  *bool
	failure  error
}

func (w *writing) Change(context.Context, service.ChangeCommand) (*service.ChangeResult, error) {
	*w.carried = w.measured.behind()
	if w.failure != nil {
		return nil, w.failure
	}
	return &service.ChangeResult{Outcome: w.outcome}, nil
}

// A measurement is carried by the publication of its host record, and counts
// after it only if that record was written.
func TestAMeasurementCountsOnlyWithItsWrittenRecord(t *testing.T) {
	digest, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	record := func(controls string) wire.SettingsDocumentChange {
		return wire.SettingsDocumentChange{Kind: "codexHost", Now: "2030-01-01T00:00:00.000Z",
			Input: `{"executablePath":"/bin/codex","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `",` +
				`"taskSource":null,` +
				`"taskControls":{` + controls + `}}`}
	}
	proven := `"message":{"kind":"codex-message-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"` + digest + `","schemaSha256":"` + other + `"}`
	for name, tc := range map[string]struct {
		status  service.Status
		failure error
		counts  bool
	}{
		"written": {status: service.Done, counts: true},
		"refused": {status: service.Refused},
		"unknown": {status: service.Unknown},
		"failed":  {failure: errors.New("lost")},
	} {
		for _, applied := range []bool{false, true} {
			m, carried := new(Measured), false
			m.Enable(true)
			o := &writing{owner: owner{t: t, outcome: service.Outcome{Status: tc.status}}, measured: m, carried: &carried, failure: tc.failure}
			d := Document{Owner: o, Claim: Lifetime(), Measured: m}
			if applied {
				apply, err := d.Applied(record(proven))
				if err != nil {
					t.Fatal(name, err)
				}
				_, _ = apply(context.Background())
			} else {
				asked := Asked{Kind: "codexHost", Now: record(proven).Now, Input: []byte(record(proven).Input)}
				run, err := Command(asked)
				if err != nil {
					t.Fatal(name, err)
				}
				_, _ = d.written(context.Background(), asked, run)
			}
			if !carried {
				t.Fatal(name, applied, "the record's publication would carry nothing")
			}
			if got := m.publishing(); (got != nil) != tc.counts {
				t.Fatalf("%s applied %t: %+v", name, applied, got)
			}
		}
	}
	// A record that fails leaves what was proven before it.
	m, carried := new(Measured), false
	m.Enable(true)
	m.read(Asked{Kind: "codexHost", Input: []byte(record(proven).Input)})
	first := m.publishing()
	d := Document{Owner: &writing{owner: owner{t: t, outcome: service.Outcome{Status: service.Refused}}, measured: m, carried: &carried}, Claim: Lifetime(), Measured: m}
	apply, err := d.Applied(record(""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apply(context.Background()); err != nil || !carried || m.behind() || m.publishing() != first {
		t.Fatal("an earlier proof was lost", err)
	}
}
