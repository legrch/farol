package policy

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

// What a recorded host says of the further controls travels with the
// publications of a launch that may control tasks, and of no other.
func TestMeasuredControlsTravelBesideTheSavedFacts(t *testing.T) {
	digest, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	recorded := func(controls string) service.Asked {
		return service.Asked{Kind: "codexHost", Input: []byte(`{"executablePath":"/bin/codex","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `"` + controls + `}`)}
	}
	message := `,"taskControls":{"message":{"kind":"codex-message-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"` + digest + `","schemaSha256":"` + other + `"}}`

	var absent *Measured
	absent.Enable(true)
	absent.read(recorded(message))
	if absent.behind() || publishing(absent) != nil {
		t.Fatal("an absent owner held something")
	}

	// A launch without control holds the proof for the owner and publishes none.
	off := new(Measured)
	if off.Held() != nil || absent.Held() != nil {
		t.Fatal("something was invented")
	}
	off.read(recorded(message))
	if off.behind() || publishing(off) != nil {
		t.Fatal("a launch without control published a proof")
	}
	if held := off.Held(); held == nil || held.ExecutableSha256 != digest || held.Message == nil {
		t.Fatalf("held %+v", held)
	}

	m := new(Measured)
	m.Enable(true)
	if m.behind() || publishing(m) != nil {
		t.Fatal("something was invented")
	}
	m.read(recorded(message))
	if !m.behind() {
		t.Fatal("a new proof is not owed to a publication")
	}
	got := publishing(m)
	if got == nil || got.ExecutableSha256 != digest || got.Message == nil || got.Message.SchemaSha256 != other || got.Interrupt != nil || m.behind() {
		t.Fatalf("published %+v", got)
	}
	// The same measurement again, and an input that says nothing, owe nothing.
	m.read(recorded(message))
	if m.read(recorded("")) != nil || m.read(service.Asked{Kind: "codexHostFailure", Input: []byte(`{"failure":"unreachable"}`)}) != nil {
		t.Fatal("an input that says nothing has something to take back")
	}
	if m.behind() {
		t.Fatal("nothing moved")
	}
	// A check that proves nothing withdraws what an earlier one proved, and still
	// says that this Codex was asked.
	m.read(recorded(`,"taskControls":{}`))
	if !m.behind() {
		t.Fatal("a withdrawn proof is not owed to a publication")
	}
	if got := publishing(m); got == nil || got.ExecutableSha256 != digest || got.Message != nil || got.Interrupt != nil || m.behind() {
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

func (w *writing) Record(ctx context.Context, command service.RecordCommand) (*service.RecordResult, error) {
	result, err := w.Change(ctx, service.ChangeCommand{Beside: command.Beside})
	if err != nil {
		return nil, err
	}
	return &service.RecordResult{Outcome: result.Outcome}, nil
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
	o.carried <- publishing(o.measured).ExecutableSha256
	if command.Beside == nil {
		undo()
	}
	return &service.ChangeResult{Outcome: outcome}, nil
}

func (o *turns) Record(ctx context.Context, command service.RecordCommand) (*service.RecordResult, error) {
	result, err := o.Change(ctx, service.ChangeCommand{Beside: command.Beside})
	if err != nil {
		return nil, err
	}
	return &service.RecordResult{Outcome: result.Outcome}, nil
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
		asked := service.Asked{Kind: "codexHost", Now: "2030-01-01T00:00:00.000Z", Input: []byte(`{"executablePath":"/bin/codex","executableSha256":"` + digest +
			`","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","taskSource":null,"taskControls":{}}`)}
		if _, err := o.Record(context.Background(), service.RecordCommand{Asked: asked, Beside: d.proven(asked)}); err != nil {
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
				asked := service.Asked{Kind: "codexHost", Now: record(proven).Now, Input: []byte(record(proven).Input)}
				_, _ = o.Record(context.Background(), service.RecordCommand{Asked: asked, Beside: d.proven(asked)})
			}
			if !carried {
				t.Fatal(name, applied, "the record's publication would carry nothing")
			}
			if got := publishing(m); (got != nil) != tc.counts {
				t.Fatalf("%s applied %t: %+v", name, applied, got)
			}
		}
	}
	// A record that fails leaves what was proven before it.
	m, carried := new(Measured), false
	m.Enable(true)
	m.read(service.Asked{Kind: "codexHost", Input: []byte(record(proven).Input)})
	first := publishing(m)
	d := Document{Owner: &writing{owner: owner{t: t, outcome: service.Outcome{Status: service.Refused}}, measured: m, carried: &carried}, Claim: Lifetime(), Measured: m}
	apply, err := d.Applied(record(""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := apply(context.Background()); err != nil || !carried || m.behind() || publishing(m) != first {
		t.Fatal("an earlier proof was lost", err)
	}
}

// chosen is a saved document with a task route over one checked Codex.
func chosen(t *testing.T, digest, route, verification string) *document.Object {
	t.Helper()
	saved, err := document.Decode([]byte(`{"nativeHosts":{"taskRoute":` + route + `,"codex":{"executablePath":"/bin/codex","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","localVerification":` + verification + `}}}`))
	if err != nil {
		t.Fatal(err)
	}
	return saved.(*document.Object)
}

func checked(path, digest string) service.Asked {
	return service.Asked{Kind: "codexHost", Input: []byte(`{"executablePath":"` + path + `","executableSha256":"` + digest + `","version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digest + `","buildId":"` + digest + `","taskSource":null,"taskControls":{}}`)}
}

// The desktop is asked to check by itself only where a measurement would be used
// and none of the chosen file is held.
func TestUnprovenNamesTheChosenCodexOnlyWhereAMeasurementIsWanted(t *testing.T) {
	digest, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	saved := chosen(t, digest, `{}`, `{}`)
	want := wire.SettingsDocumentUnproven{ExecutablePath: "/bin/codex", ExecutableSha256: digest}

	var absent *Measured
	off := new(Measured)
	if absent.unproven(saved) != nil || off.unproven(saved) != nil {
		t.Fatal("asked where nothing would use it")
	}
	// Without the switch only an unfinished task asks, and it is read once.
	asked := 0
	owed := new(Measured)
	owed.Owe(func() bool { asked++; return true })
	for range 2 {
		if got := owed.unproven(saved); got == nil || *got != want {
			t.Fatalf("owed %+v", got)
		}
	}
	none := new(Measured)
	none.Owe(func() bool { return false })
	if asked != 1 || none.unproven(saved) != nil {
		t.Fatal("read", asked)
	}

	on := new(Measured)
	on.Enable(true)
	on.Owe(func() bool { t.Error("the journal was read where the switch is on"); return false })
	if got := on.unproven(saved); got == nil || *got != want {
		t.Fatalf("enabled %+v", got)
	}
	for name, without := range map[string]*document.Object{
		"no document": nil,
		"no route":    chosen(t, digest, `null`, `{}`),
		"disproven":   chosen(t, digest, `{}`, `null`),
	} {
		if got := on.unproven(without); got != nil {
			t.Fatal(name, got)
		}
	}
	on.read(checked("/bin/codex", other))
	if on.unproven(saved) == nil {
		t.Fatal("another file's measurement counted")
	}
	on.read(checked("/bin/codex", digest))
	if got := on.unproven(saved); got != nil {
		t.Fatal("asked again", got)
	}
}

// A check nobody asked for is taken only for the chosen path and file, and never
// in the place of one already held.
func TestRecheckTakesOnlyTheChosenFile(t *testing.T) {
	digest, other := strings.Repeat("a", 64), strings.Repeat("b", 64)
	saved := chosen(t, digest, `{}`, `{}`)
	m := new(Measured)
	m.Enable(true)
	for name, asked := range map[string]service.Asked{
		"another path":    checked("/bin/other", digest),
		"another digest":  checked("/bin/codex", other),
		"another version": {Kind: hostKind, Input: []byte(strings.Replace(string(checked("/bin/codex", digest).Input), "1.2.3", "1.2.4", 1))},
		"another schema":  {Kind: hostKind, Input: []byte(strings.Replace(string(checked("/bin/codex", digest).Input), `"schemaSha256":"`+digest, `"schemaSha256":"`+other, 1))},
		"not a check":     {Kind: hostKind, Input: []byte(`{}`)},
		"not JSON":        {Kind: hostKind, Input: []byte(`{`)},
	} {
		if m.recheck(saved, asked) || m.Held() != nil {
			t.Fatal(name, m.Held())
		}
	}
	if !m.recheck(saved, checked("/bin/codex", digest)) || m.Held() == nil || m.Held().ExecutableSha256 != digest {
		t.Fatal("not taken", m.Held())
	}
	first := m.Held()
	if m.recheck(saved, checked("/bin/codex", digest)) || m.Held() != first {
		t.Fatal("replaced what was held")
	}
}

// publishes gives a publication what it takes, over the saved document.
type publishes struct {
	owner
	saved *document.Object
	took  []bool
}

func (o *publishes) Publish(_ context.Context, command service.PublishCommand) (*service.PublishResult, error) {
	status := service.Done
	if command.Takes != nil {
		taken := command.Takes(o.saved)
		o.took = append(o.took, taken)
		if !taken {
			status = service.Refused
		}
	}
	return &service.PublishResult{Outcome: service.Outcome{Status: status, Document: o.saved, Served: peer.Served{Kind: peer.ServedNone}}}, nil
}

// The publication method takes the desktop's own check, and every state says
// what is still wanted of it.
func TestAPublicationTakesTheDesktopsOwnCheck(t *testing.T) {
	digest := strings.Repeat("a", 64)
	o := &publishes{owner: owner{t: t}, saved: chosen(t, digest, `{}`, `{}`)}
	m := new(Measured)
	m.Enable(true)
	// A connector that runs refuses a publication, and no check: a check that is
	// taken withdraws nothing.
	held := 0
	d := Document{Owner: o, Claim: Lifetime(), Measured: m, Hold: func(context.Context) (func(), string) {
		if held++; held > 1 {
			return nil, "CONNECTOR_STOP_REQUIRED"
		}
		return func() {}, ""
	}}
	body := func(asked service.Asked) string {
		raw, err := json.Marshal(wire.SettingsDocumentPublish{Measured: new(string(asked.Input))})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	_, answer := call(t, d, "computer.settings.document.publish", "publish-1", `{}`)
	if answer.Status != "done" || answer.State.Unproven == nil || answer.State.Unproven.ExecutableSha256 != digest || len(o.took) != 0 {
		t.Fatalf("a plain publication %+v", answer)
	}
	_, answer = call(t, d, "computer.settings.document.publish", "publish-2", body(checked("/bin/other", digest)))
	if answer.Status != "refused" || answer.State.Unproven == nil || m.Held() != nil {
		t.Fatalf("another file %+v", answer)
	}
	_, answer = call(t, d, "computer.settings.document.publish", "publish-3", body(checked("/bin/codex", digest)))
	if answer.Status != "done" || answer.State.Unproven != nil || m.Held() == nil || !slices.Equal(o.took, []bool{false, true}) || held != 1 {
		t.Fatalf("the chosen file %+v %v, held %d", answer, o.took, held)
	}
	_, answer = call(t, d, "computer.settings.document.publish", "publish-4", `{}`)
	if answer.Status != "refused" || answer.Code == nil || *answer.Code != "CONNECTOR_STOP_REQUIRED" || held != 2 {
		t.Fatalf("a publication beside a connector %+v", answer)
	}
}

// publishing is one acknowledged publication of what is held.
func publishing(m *Measured) *wire.TaskSourceControls {
	controls := m.offered()
	m.carried(controls)
	return controls
}
