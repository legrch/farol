package install

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/publisher"
)

// The record bytes are the compact JSON of the fields in declaration order;
// the manifest is the verified file compacted.
func TestEncodeBytes(t *testing.T) {
	manifest := append(bytes.ReplaceAll(manifestJSON(t, nil), []byte(","), []byte(", ")), '\n')
	compact := bytes.ReplaceAll(bytes.TrimSuffix(manifest, []byte("\n")), []byte(", "), []byte(","))
	record := Record{Schema: Schema, ID: strings.Repeat("0123456789abcdef", 2), Version: "0.5.20", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64), Installed: Slot, Profile: "/Users/owner/Library/Application Support/io.github.legrch.farol", Manifest: manifest}
	for _, phase := range []string{PhasePending, PhaseRefused, PhaseCompleted} {
		record.Phase = phase
		data, err := Encode(record)
		want := `{"schema":"farol.bootstrap-install/2","id":"0123456789abcdef0123456789abcdef","phase":"` + phase + `","version":"0.5.20","buildId":"` + strings.Repeat("c", 64) + `","digest":"` + strings.Repeat("d", 64) + `","installed":"/Applications/Farol.app","profile":"/Users/owner/Library/Application Support/io.github.legrch.farol","manifest":` + string(compact) + `}`
		if err != nil || string(data) != want {
			t.Fatalf("%s record = %s, %v\nwant %s", phase, data, err, want)
		}
		if err := AdmitPrevious(data, publisher.Pin{}); (err == nil) != (phase != PhasePending) {
			t.Fatalf("%s admission = %v", phase, err)
		}
	}
	minimal := Record{Schema: "farol.bootstrap-install/1", ID: strings.Repeat("a", 32), Phase: PhaseCompleted}
	if data, err := Encode(minimal); err != nil || string(data) != `{"schema":"farol.bootstrap-install/1","id":"`+strings.Repeat("a", 32)+`","phase":"completed","version":"","buildId":"","digest":""}` {
		t.Fatalf("minimal record = %s, %v", data, err)
	}
	large := minimal
	large.Version = strings.Repeat("9", 4096)
	if data, err := Encode(large); data != nil || code(err) != "INSTALL_CUSTODY_UNAVAILABLE" {
		t.Fatalf("oversized record = %d bytes, %v", len(data), err)
	}
	invalid := minimal
	invalid.Manifest = json.RawMessage("{")
	if data, err := Encode(invalid); data != nil || code(err) != "INSTALL_CUSTODY_UNAVAILABLE" {
		t.Fatalf("unencodable record = %s, %v", data, err)
	}
}

func TestAdmitPrevious(t *testing.T) {
	manifest := manifestJSON(t, nil)
	completed := Record{Schema: Schema, ID: strings.Repeat("f", 32), Phase: PhaseCompleted, Version: "0.5.20", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64), Installed: Slot, Profile: "/Users/owner/Library/Application Support/io.github.legrch.farol", Manifest: manifest}
	encode := func(value any) []byte {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if err := AdmitPrevious(encode(completed), publisher.Pin{}); err != nil {
		t.Fatalf("completed record refused: %v", err)
	}
	refused := completed
	refused.Phase = PhaseRefused
	if err := AdmitPrevious(encode(refused), publisher.Pin{}); err != nil {
		t.Fatalf("refused record refused: %v", err)
	}
	for _, phase := range []string{"pending", "unknown", "completed", "refused"} {
		err := AdmitPrevious(encode(Record{Schema: "farol.bootstrap-install/1", ID: strings.Repeat("a", 32), Phase: phase}), publisher.Pin{})
		if (err == nil) != (phase == "completed" || phase == "refused") {
			t.Fatalf("schema 1 phase %s admission = %v", phase, err)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*Record)
	}{
		{"pending", func(r *Record) { r.Phase = PhasePending }},
		{"unknown schema", func(r *Record) { r.Schema = "farol.bootstrap-install/3" }},
		{"short id", func(r *Record) { r.ID = strings.Repeat("f", 31) }},
		{"upper id", func(r *Record) { r.ID = strings.Repeat("F", 32) }},
		{"other slot", func(r *Record) { r.Installed = "/Applications/Farol Dev.app" }},
		{"no profile", func(r *Record) { r.Profile = "" }},
		{"version", func(r *Record) { r.Version = "0.5.21" }},
		{"build", func(r *Record) { r.BuildID = strings.Repeat("0", 64) }},
		{"digest", func(r *Record) { r.Digest = strings.Repeat("0", 64) }},
		{"manifest", func(r *Record) { r.Manifest = json.RawMessage(`{}`) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			record := completed
			tc.change(&record)
			if err := AdmitPrevious(encode(record), publisher.Pin{}); code(err) != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
				t.Fatalf("error = %v", err)
			}
		})
	}
	var fields map[string]any
	if err := json.Unmarshal(encode(completed), &fields); err != nil {
		t.Fatal(err)
	}
	fields["extra"] = true
	if err := AdmitPrevious(encode(fields), publisher.Pin{}); code(err) != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
		t.Fatalf("unknown field: %v", err)
	}
	if err := AdmitPrevious([]byte("{"), publisher.Pin{}); code(err) != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
		t.Fatalf("malformed record: %v", err)
	}
}

// Over an empty slot a pending record admits too, and only a consistent one.
func TestAdmitOverEmptySlot(t *testing.T) {
	pending := Record{Schema: Schema, ID: strings.Repeat("f", 32), Phase: PhasePending, Version: "0.5.20", BuildID: strings.Repeat("c", 64), Digest: strings.Repeat("d", 64), Installed: Slot, Profile: "/Users/owner/Library/Application Support/io.github.legrch.farol", Manifest: manifestJSON(t, nil)}
	admitted := func(record Record) error {
		data, err := Encode(record)
		if err != nil {
			t.Fatal(err)
		}
		return AdmitOverEmptySlot(data, publisher.Pin{})
	}
	if err := admitted(pending); err != nil {
		t.Fatalf("pending record refused: %v", err)
	}
	for name, change := range map[string]func(*Record){
		"unknown phase": func(r *Record) { r.Phase = "moved" },
		"digest":        func(r *Record) { r.Digest = strings.Repeat("0", 64) },
		"other slot":    func(r *Record) { r.Installed = "/Applications/Farol Dev.app" },
	} {
		record := pending
		change(&record)
		if err := admitted(record); code(err) != "INSTALL_PREVIOUS_OUTCOME_UNKNOWN" {
			t.Fatalf("%s: %v", name, err)
		}
	}
}
