package policy

import (
	"context"
	"errors"
	"strings"
	"sync"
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

	// A launch without control holds the proof for the owner and publishes none.
	off := new(Measured)
	if off.Held() != nil || absent.Held() != nil {
		t.Fatal("something was invented")
	}
	off.read(recorded(message))
	if off.behind() || off.publishing() != nil {
		t.Fatal("a launch without control published a proof")
	}
	if held := off.Held(); held == nil || held.ExecutableSha256 != digest || held.Message == nil {
		t.Fatalf("held %+v", held)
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

func (w *writing) Change(_ context.Context, command service.ChangeCommand) (*service.ChangeResult, error) {
	undo := command.Beside()
	*w.carried = w.measured.behind()
	if w.failure != nil || w.outcome.Status != service.Done {
		undo()
	}
	if w.failure != nil {
		return nil, w.failure
	}
	return &service.ChangeResult{Outcome: w.outcome}, nil
}

// turns gives one change at a time the document, as its owner does.
type turns struct {
	owner
	turn                   sync.Mutex
	asked, inside, release chan struct{}
	measured               *Measured
	carried                chan string
}

func (o *turns) Change(_ context.Context, command service.ChangeCommand) (*service.ChangeResult, error) {
	o.asked <- struct{}{}
	o.turn.Lock()
	defer o.turn.Unlock()
	undo := func() {}
	if command.Beside != nil {
		undo = command.Beside()
	}
	o.inside <- struct{}{}
	<-o.release
	outcome := service.Outcome{Status: service.Done}
	o.carried <- o.measured.publishing().ExecutableSha256
	if command.Beside == nil {
		undo()
	}
	return &service.ChangeResult{Outcome: outcome}, nil
}

// A change that waits for its turn has stated nothing yet: the publication of the
// one that holds it carries that one's measurement.
func TestAMeasurementIsTakenInItsChangesTurn(t *testing.T) {
	digests := []string{strings.Repeat("a", 64), strings.Repeat("b", 64)}
	m := new(Measured)
	m.Enable(true)
	o := &turns{owner: owner{t: t}, asked: make(chan struct{}, 2), inside: make(chan struct{}, 2), release: make(chan struct{}), measured: m, carried: make(chan string, 2)}
	d := Document{Owner: o, Claim: Lifetime(), Measured: m}
	change := func(digest string) {
		asked := Asked{Kind: "codexHost", Now: "2030-01-01T00:00:00.000Z", Input: []byte(`{"executablePath":"/bin/codex","executableSha256":"` + digest +
			`","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","taskSource":null,"taskControls":{}}`)}
		run, err := Command(asked)
		if err != nil {
			t.Error(err)
			return
		}
		if _, err := d.written(context.Background(), asked, run); err != nil {
			t.Error(err)
		}
	}
	go change(digests[0])
	<-o.asked
	<-o.inside
	go change(digests[1])
	<-o.asked
	for _, want := range digests {
		o.release <- struct{}{}
		if got := <-o.carried; got != want {
			t.Fatalf("published with the measurement of %.1s, want %.1s", got, want)
		}
	}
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
